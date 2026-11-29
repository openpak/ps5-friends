package accountcore

import (
	"context"
	"strings"

	"github.com/openpak/ps5-common/ids"
)

// ResolveCoreAccount translates a wire account identifier into a core account UUID.
// If id is already a UUID it is returned lowercased without a network call. Otherwise it is
// looked up as a subject in the "ps5" link namespace; an absent or inactive link returns an
// *Error with CodeNotFound.
func ResolveCoreAccount(ctx context.Context, core Core, id string) (string, error) {
	if ids.IsUUID(id) {
		return strings.ToLower(id), nil
	}
	l, err := core.GetLinkBySubject(ctx, Namespace, id)
	if err != nil {
		return "", err
	}
	if l == nil || l.State != StateActive || l.AccountID == "" {
		return "", &Error{Code: CodeNotFound, Message: "no active ps5 link"}
	}
	return strings.ToLower(l.AccountID), nil
}

// ProjectPSNAccount translates a core account UUID into its PS5 wire identity (PSN 64-bit decimal
// subject id and online id). If the account has no active "ps5" link (for example a cross-platform
// friend from Switch or Wii U), psnID falls back to coreID and onlineID is empty, with nil error.
func ProjectPSNAccount(ctx context.Context, core Core, coreID string) (psnID, onlineID string, err error) {
	l, err := core.GetActiveLinkByAccount(ctx, Namespace, coreID)
	if err != nil {
		if IsNotFound(err) {
			return coreID, "", nil
		}
		return "", "", err
	}
	if l != nil && l.SubjectID != "" {
		return l.SubjectID, l.PublicCode, nil
	}
	return coreID, "", nil
}
