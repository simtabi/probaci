package fleet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/status"
)

// service asks a CI service whose agents register themselves: Buildkite, Azure Pipelines
// or CircleCI.
type service struct {
	site    string
	baseURL string
	auth    string         // the Authorization header
	why     map[int]string // what a refusal means there
	http    *http.Client
}

func basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// send returns the service's status too, for the callers that expect one that is not a success.
func (s service) send(ctx context.Context, method, path string, body, into any) (int, error) {
	var data io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		data = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, data)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", s.auth)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	got, code, err := status.Send(s.http, req, answerLimit)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "%s cannot be reached: %v", s.site, err)
	}
	// Azure answers a token that it does not know with 203 and its sign-in page.
	if code >= 200 && code < 300 && code != http.StatusNonAuthoritativeInfo {
		if into != nil {
			if err := json.Unmarshal(got, into); err != nil {
				return code, exitcode.New(exitcode.Environment, "%s's answer to %s cannot be read: %v", s.site, path, err)
			}
		}
		return code, nil
	}
	why := s.why[code]
	switch {
	case why != "":
	case code == http.StatusUnauthorized || code == http.StatusNonAuthoritativeInfo:
		why = ": the token is not accepted; it may have expired"
	case code == http.StatusNotFound:
		why = ": it does not exist, or the token cannot see it"
	case code == http.StatusTooManyRequests:
		why = ": too many requests; the limit is used up for now"
	}
	return code, exitcode.New(exitcode.Environment, "%s answered %d for %s%s", s.site, code, path, why)
}

func (s service) get(ctx context.Context, path string, into any) error {
	_, err := s.send(ctx, http.MethodGet, path, nil, into)
	return err
}

// nameID is a number for a runner whose service gives it one only once it has started, and
// not always as a number.
func nameID(name string) int64 {
	sum := sha256.Sum256([]byte(name))
	return int64(binary.BigEndian.Uint64(sum[:8]) >> 2) // two bits are gone, so it fits
}

// parts are the two halves of the place: ORGANISATION/CLUSTER, ORGANISATION/POOL or
// NAMESPACE/CLASS.
func (c Connection) parts() (string, string) {
	org, part, _ := strings.Cut(c.Org, "/")
	return org, part
}
