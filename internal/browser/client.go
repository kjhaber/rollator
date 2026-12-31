package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ErrToken is a bridge refusing the token.
var ErrToken = errors.New("the browser bridge refused rollator's token")

// Do asks the bridge at base to run req. An error means the bridge couldn't
// be asked (unreachable, wrong token); a Result with OK false is the action
// itself failing.
func Do(ctx context.Context, base, token string, req Request) (Result, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Result{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/do", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set(TokenHeader, token)
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return Result{}, ErrToken
	default:
		return Result{}, fmt.Errorf("the browser bridge answered %s", resp.Status)
	}
	var r Result
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return Result{}, fmt.Errorf("the browser bridge's answer: %w", err)
	}
	return r, nil
}
