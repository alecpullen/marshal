package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"marshal/internal/oauth"
	"marshal/internal/redact"
)

// codexDevicePath* are the codex sign-in endpoints. They are the flow the
// probe recorded (cmd/marshal/probe_codex/auth.go) rather than RFC 8628.
const (
	codexDeviceUserCodePath = "/api/accounts/deviceauth/usercode"
	codexDeviceTokenPath    = "/api/accounts/deviceauth/token"
	codexDeviceVerifyPath   = "/codex/device"
	codexDeviceRedirectPath = "/deviceauth/callback"
)

// codexDeviceCodeTTL is how long a code stays good after ChatGPT issued it.
const codexDeviceCodeTTL = 15 * time.Minute

// codexDeviceMaxInterval caps the polling pace after ChatGPT asks us to slow
// down with 429.
const codexDeviceMaxInterval = 30 * time.Second

// deviceCodeClock is replaced in tests so expiry math stays deterministic.
var deviceCodeClock = time.Now

// DeviceCode is one sign-in waiting for a person: the page to open, the code
// to type there, and when it stops working.
type DeviceCode struct {
	URL       string
	Code      string
	ExpiresAt time.Time
}

// ErrDeviceCodeUnavailable: ChatGPT gave no code. The account may not allow
// signing in with one.
var ErrDeviceCodeUnavailable = errors.New("chatgpt gave no sign-in code")

// ErrDeviceCodeExpired: nobody approved the code in time.
var ErrDeviceCodeExpired = errors.New("the sign-in code ran out")

// ErrDeviceCodeRefused: ChatGPT ended the sign-in.
var ErrDeviceCodeRefused = errors.New("chatgpt refused the sign-in")

// AuthorizeCodexDevice asks for a code, hands it to show once, waits until it
// is approved, and stores the tokens through engine. It ends with ctx, with
// one of the errors above, or with the store's. Until it succeeds nothing is
// stored, and an existing sign-in is untouched.
func AuthorizeCodexDevice(ctx context.Context, engine *oauth.Engine, show func(DeviceCode)) error {
	if engine == nil {
		return errors.New("openai_codex: OAuth engine is required")
	}
	if show == nil {
		show = func(DeviceCode) {}
	}

	base := strings.TrimRight(engine.Flow.Issuer, "/")
	if base == "" {
		base = codexIssuer
	}
	clientID := engine.Flow.ClientID
	if clientID == "" {
		clientID = codexClientID
	}
	tokenEndpoint := engine.Flow.TokenURL
	if tokenEndpoint == "" {
		tokenEndpoint = base + "/oauth/token"
	}
	hc := engine.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}

	uc, err := requestDeviceCode(ctx, hc, base+codexDeviceUserCodePath, clientID)
	if err != nil {
		return err
	}

	interval := parseDeviceInterval(uc.Interval)
	expiresAt := deviceCodeClock().Add(codexDeviceCodeTTL)
	show(DeviceCode{
		URL:       base + codexDeviceVerifyPath,
		Code:      uc.Code,
		ExpiresAt: expiresAt,
	})

	code, verifier, err := pollDeviceCode(ctx, hc, base+codexDeviceTokenPath, uc.DeviceAuthID, uc.Code, interval, expiresAt)
	if err != nil {
		return err
	}

	tokens, err := oauth.Exchange(ctx, hc, tokenEndpoint, code, base+codexDeviceRedirectPath, clientID, verifier)
	if err != nil {
		var te *oauth.TokenError
		if errors.As(err, &te) {
			return fmt.Errorf("chatgpt token exchange: HTTP %d", te.Status)
		}
		return fmt.Errorf("chatgpt token exchange: %w", err)
	}
	tokens.ClientID = clientID
	tokens.TokenEndpoint = tokenEndpoint
	redact.RegisterSecret(tokens.AccessToken)
	redact.RegisterSecret(tokens.RefreshToken)
	return engine.StoreTokens(ctx, tokens)
}

// CodexPlan is the plan the stored access token names, such as "plus". It is
// empty when nothing is stored or the token does not say.
func CodexPlan(ctx context.Context, engine *oauth.Engine) string {
	if engine == nil {
		return ""
	}
	stored, err := engine.LoadToken(ctx)
	if err != nil || stored == nil {
		return ""
	}
	return codexAuthClaimString(stored.AccessToken, codexPlanTypeClaim)
}

// deviceCodeRequest is ChatGPT's answer to the user-code request.
type deviceCodeRequest struct {
	DeviceAuthID string          `json:"device_auth_id"`
	UserCode     string          `json:"user_code"`
	UserCodeAlt  string          `json:"usercode"`
	Interval     json.RawMessage `json:"interval"`
	Code         string          `json:"-"`
}

// requestDeviceCode asks ChatGPT for a code to show. A refusal or an answer
// without a code is ErrDeviceCodeUnavailable; a failed connection keeps its
// own error.
func requestDeviceCode(ctx context.Context, hc *http.Client, url, clientID string) (deviceCodeRequest, error) {
	body, err := json.Marshal(map[string]string{"client_id": clientID})
	if err != nil {
		return deviceCodeRequest{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return deviceCodeRequest{}, fmt.Errorf("chatgpt device sign-in: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return deviceCodeRequest{}, fmt.Errorf("chatgpt device sign-in: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return deviceCodeRequest{}, fmt.Errorf("%w: HTTP %d", ErrDeviceCodeUnavailable, resp.StatusCode)
	}
	var uc deviceCodeRequest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&uc); err != nil {
		return deviceCodeRequest{}, fmt.Errorf("%w: unreadable answer", ErrDeviceCodeUnavailable)
	}
	uc.Code = uc.UserCode
	if uc.Code == "" {
		uc.Code = uc.UserCodeAlt
	}
	if uc.Code == "" {
		return deviceCodeRequest{}, fmt.Errorf("%w: no code in the answer", ErrDeviceCodeUnavailable)
	}
	uc.UserCode = uc.Code
	return uc, nil
}

// parseDeviceInterval reads ChatGPT's polling interval, which it sends either
// as a string or as a number. Missing, unreadable or under one second means
// five seconds.
func parseDeviceInterval(raw json.RawMessage) time.Duration {
	secs := 5
	if len(raw) > 0 && string(raw) != "null" {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				secs = n
			}
		} else {
			var n int
			if err := json.Unmarshal(raw, &n); err == nil {
				secs = n
			}
		}
	}
	if secs < 1 {
		secs = 5
	}
	return time.Duration(secs) * time.Second
}

// pollDeviceCode polls until ChatGPT issues an authorization code or the code
// runs out. A pending answer (403 or 404), a 5xx or a failed connection waits
// and tries again; 429 doubles the interval; any other answer is a refusal.
func pollDeviceCode(ctx context.Context, hc *http.Client, url, deviceAuthID, userCode string, interval time.Duration, expiresAt time.Time) (string, string, error) {
	payload, err := json.Marshal(map[string]string{
		"device_auth_id": deviceAuthID,
		"user_code":      userCode,
	})
	if err != nil {
		return "", "", err
	}

	wait := func(d time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		remaining := expiresAt.Sub(deviceCodeClock())
		if remaining <= 0 {
			return ErrDeviceCodeExpired
		}
		if remaining < d {
			d = remaining
		}
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
		if !deviceCodeClock().Before(expiresAt) {
			return ErrDeviceCodeExpired
		}
		return nil
	}

	for {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if !deviceCodeClock().Before(expiresAt) {
			return "", "", ErrDeviceCodeExpired
		}

		reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return "", "", fmt.Errorf("chatgpt device sign-in: build poll request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return "", "", ctx.Err()
			}
			if err := wait(interval); err != nil {
				return "", "", err
			}
			continue
		}

		status := resp.StatusCode
		var body []byte
		if status >= 200 && status < 300 {
			body, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		}
		_ = resp.Body.Close()
		cancel()

		switch {
		case status >= 200 && status < 300:
			var ok struct {
				AuthorizationCode string `json:"authorization_code"`
				CodeVerifier      string `json:"code_verifier"`
			}
			if err := json.Unmarshal(body, &ok); err != nil {
				return "", "", fmt.Errorf("%w: unreadable answer", ErrDeviceCodeRefused)
			}
			if ok.AuthorizationCode == "" || ok.CodeVerifier == "" {
				return "", "", fmt.Errorf("%w: incomplete answer", ErrDeviceCodeRefused)
			}
			return ok.AuthorizationCode, ok.CodeVerifier, nil
		case status == http.StatusForbidden || status == http.StatusNotFound:
			if err := wait(interval); err != nil {
				return "", "", err
			}
		case status == http.StatusTooManyRequests:
			interval *= 2
			if interval > codexDeviceMaxInterval {
				interval = codexDeviceMaxInterval
			}
			if err := wait(interval); err != nil {
				return "", "", err
			}
		case status >= 500:
			if err := wait(interval); err != nil {
				return "", "", err
			}
		default:
			return "", "", fmt.Errorf("%w: HTTP %d", ErrDeviceCodeRefused, status)
		}
	}
}
