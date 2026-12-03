package gigachat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/explanation"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/google/uuid"
)

// RefreshToken is only called by the app lifecycle, never by Select or a job.
// A failed refresh retains a previously acquired token until its actual expiry.
func (c *Client) RefreshToken(ctx context.Context) error {
	if !c.Configured() {
		return explanation.ErrNotConfigured
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, domain.HTTPAttemptTime)
	defer cancel()
	id, err := uuid.NewRandom()
	if err != nil {
		return explanation.ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.OAuthEndpoint,
		strings.NewReader(url.Values{"scope": []string{c.config.Scope}}.Encode()))
	if err != nil {
		return explanation.ErrUnavailable
	}
	req.Header.Set("Authorization", "Basic "+c.config.Credentials)
	req.Header.Set("RqUID", id.String())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	response, err := c.http.Do(req)
	if err != nil {
		return networkError(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return explanation.ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, responseLimit+1))
	if err != nil {
		return networkError(ctx, err)
	}
	if len(body) > responseLimit {
		return explanation.ErrInvalidResponse
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresAt   int64  `json:"expires_at"`
	}
	if json.Unmarshal(body, &token) != nil || token.AccessToken == "" || strings.ContainsAny(token.AccessToken, "\r\n") ||
		!time.Now().Add(5*time.Second).Before(time.UnixMilli(token.ExpiresAt)) {
		return explanation.ErrInvalidResponse
	}
	c.mu.Lock()
	c.token, c.expires = token.AccessToken, time.UnixMilli(token.ExpiresAt)
	c.mu.Unlock()
	return nil
}

// RunTokenRefresh performs authentication outside every analysis budget. No
// provider response, credentials or low-level transport error is logged.
func (c *Client) RunTokenRefresh(ctx context.Context) {
	if !c.Configured() {
		return
	}
	for {
		_ = c.RefreshToken(ctx)
		c.mu.RLock()
		wait := time.Until(c.expires.Add(-time.Minute))
		c.mu.RUnlock()
		// Failed/short-lived grants must not spin or overload the OAuth endpoint.
		if wait < 30*time.Second {
			wait = 30 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
