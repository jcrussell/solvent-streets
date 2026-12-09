package httpio

import (
	"fmt"
	"net/http"

	"github.com/jcrussell/solvent-streets/internal/redact"
	"github.com/jcrussell/solvent-streets/internal/textutil"
)

// snippetLen is how many runes of a failed response's body a StatusError
// quotes.
const snippetLen = 200

// StatusError is a response other than 200 OK: its status and the start of
// its body, secrets redacted.
type StatusError struct {
	Code    int
	Snippet string
}

func (e *StatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Code, e.Snippet) }

// Do sends req and returns the response body, read under limit
// (ReadAllLimit). The body is read before the status is checked, so a
// failure can quote it (*StatusError) and the connection is drained for
// reuse. A transport error comes back with the request's secrets redacted.
func Do(client *http.Client, req *http.Request, limit int64) ([]byte, error) {
	resp, err := client.Do(req) //nolint:gosec // G704: Do sends the caller's request; each caller vets its own URL (ValidatePublicHTTPURL for ArcGIS)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := ReadAllLimit(resp.Body, limit)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{
			Code:    resp.StatusCode,
			Snippet: redact.String(textutil.TruncateRunes(string(body), snippetLen, "...")),
		}
	}
	return body, nil
}
