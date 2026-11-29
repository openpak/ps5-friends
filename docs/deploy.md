# Deploy: ps5-friends

## Run

```sh
cp example.env .env              # set PS5_TOKEN_KEY, PS5_ACCOUNT_CORE_URL, PS5_ACCOUNT_CORE_TOKEN
set -a; source .env; set +a
GOWORK=off go run ./cmd/ps5-friends
```

```sh
GOWORK=off go vet ./... && GOWORK=off go test ./...
docker build -t ps5-friends .
```

## Configuration

| Variable | Required | Default | Meaning |
|---|---|---|---|
| `PS5_ADDR` | no | `:8080` | HTTP listen address |
| `PS5_TOKEN_KEY` | yes | | HMAC key for bearer tokens (>= 32 bytes), shared with ps5-auth |
| `PS5_LOG_LEVEL` | no | `info` | `debug`, `info`, `warn`, `error` |
| `PS5_ACCOUNT_CORE_URL` | yes | | OpenPak account core gRPC URL (e.g. `http://openpak-account:7000`); required unless `PS5_DEV_MEMORY=1` |
| `PS5_ACCOUNT_CORE_TOKEN` | yes | | Account core internal key (`x-internal-key`); required with `PS5_ACCOUNT_CORE_URL` |
| `PS5_DEV_MEMORY` | no | | `1`: keep state in memory, lost on restart (local development only) |

## Shared host: m.np.playstation.com

`m.np.playstation.com` is one DNS name for ps5-profile, ps5-friends, ps5-trophy and ps5-messaging, so Traefik
routes by path prefix. This service takes (priority above ps5-profile's catch-alls is not needed because the
prefixes are disjoint):

```yaml
http:
  routers:
    ps5-friends:
      rule: >-
        Host(`m.np.playstation.com`) && (
        PathRegexp(`^/api/userProfile/v1/internal/users/[^/]+/(friends|blocks|basicPresences)(/.*)?$`))
      service: ps5-friends
      tls: {}
  services:
    ps5-friends:
      loadBalancer:
        servers: [{url: "http://openpak-ps5-friends:8080"}]
```

ps5-profile owns `/api/userProfile/v1/internal/users/me/profiles` and `/users/{id}/profiles` (and v2); keep its
rule to `.../profiles` so nothing overlaps. The regex above must not be widened to the whole `userProfile` tree.

## Storage

`ps5-friends` has no database of its own. Friends, pending requests, blocks and interaction checks are served
directly from the OpenPak account core (`openpak.account.v1.Social`), and live presence rides the account core's
`Sessions` service (`RegisterSession`, `Heartbeat`, `ExpireSession`, `GetPresence`), with PSN 64-bit decimal
account ids translated via the `ps5` link namespace. Only transient PS5-shaped presence display metadata
(`gameTitleInfoList`, `platform`) is cached in memory for the duration of a session lease. The service refuses to
start without `PS5_ACCOUNT_CORE_URL` and `PS5_ACCOUNT_CORE_TOKEN` unless `PS5_DEV_MEMORY=1`.

## Release

Tag `v*.*.*` publishes `ghcr.io/openpak/ps5-friends`; deployed hosts auto-update from it.

## Account erasure

`DELETE /internal/accounts/{account_id}/data` with `Authorization: Bearer <ACCOUNT_ERASE_KEY>` listens on
`ERASE_ADDR` (default `:9099`, container network only, never published) when `ACCOUNT_ERASE_KEY` is set. Durable
friendships, requests and blocks are owned and erased by the account core itself; this endpoint drops any
ephemeral PS5 presence cache entries and expires tracked sessions for the account.
