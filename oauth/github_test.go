package oauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// githubStubTransport is an http.RoundTripper that returns a canned response
// and records how many requests were sent.
type githubStubTransport struct {
	statusCode  int
	header      http.Header
	body        string
	bodyReadErr error
	err         error
	calls       int
}

func (s *githubStubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	header := s.header
	if header == nil {
		header = make(http.Header)
	}
	var body io.ReadCloser
	if s.bodyReadErr != nil {
		body = &githubErrorBody{err: s.bodyReadErr}
	} else {
		body = io.NopCloser(strings.NewReader(s.body))
	}
	return &http.Response{
		StatusCode:    s.statusCode,
		Status:        fmt.Sprintf("%d %s", s.statusCode, http.StatusText(s.statusCode)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          body,
		ContentLength: int64(len(s.body)),
		Request:       req,
	}, nil
}

type githubErrorBody struct {
	err error
}

func (b *githubErrorBody) Read([]byte) (int, error) { return 0, b.err }
func (b *githubErrorBody) Close() error             { return nil }

func withGitHubStubTransport(t *testing.T, stub *githubStubTransport) {
	t.Helper()
	original := http.DefaultTransport
	http.DefaultTransport = stub
	t.Cleanup(func() {
		http.DefaultTransport = original
	})
}

func requireGitHubOAuthError(t *testing.T, err error) *OAuthError {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	var oauthErr *OAuthError
	if !errors.As(err, &oauthErr) {
		t.Fatalf("expected *OAuthError, got %T: %v", err, err)
	}
	return oauthErr
}

func requireGitHubTokenFailedError(t *testing.T, err error) *OAuthError {
	t.Helper()
	oauthErr := requireGitHubOAuthError(t, err)
	if oauthErr.Message == nil {
		t.Fatal("OAuthError.Message is nil")
	}
	if oauthErr.Message.Key != msgTokenFailed {
		t.Fatalf("message key = %q, want %q", oauthErr.Message.Key, msgTokenFailed)
	}
	if got := oauthErr.Message.Params["provider"]; got != "GitHub" {
		t.Fatalf("message provider = %v, want GitHub", got)
	}
	return oauthErr
}

func TestGitHubProviderExchangeToken_ResponseFailuresMapToOAuthError(t *testing.T) {
	tests := []struct {
		name        string
		statusCode  int
		contentType string
		body        string
		wantRawPart string
	}{
		{
			name:        "429 with HTML error page",
			statusCode:  http.StatusTooManyRequests,
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>Too Many Requests</body></html>",
			wantRawPart: "429",
		},
		{
			name:        "400 with JSON error body",
			statusCode:  http.StatusBadRequest,
			contentType: "application/json",
			body:        `{"error":"bad_verification_code"}`,
			wantRawPart: "400",
		},
		{
			name:        "200 with HTML body",
			statusCode:  http.StatusOK,
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>unexpected page</body></html>",
			wantRawPart: "text/html",
		},
		{
			name:        "200 with missing content type",
			statusCode:  http.StatusOK,
			contentType: "",
			body:        `{"access_token":"gho_token"}`,
			wantRawPart: "content type",
		},
		{
			name:        "200 with malformed JSON",
			statusCode:  http.StatusOK,
			contentType: "application/json",
			body:        `{not-json`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := make(http.Header)
			if tt.contentType != "" {
				header.Set("Content-Type", tt.contentType)
			}
			stub := &githubStubTransport{
				statusCode: tt.statusCode,
				header:     header,
				body:       tt.body,
			}
			withGitHubStubTransport(t, stub)

			token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "test-code", nil)
			if token != nil {
				t.Fatalf("expected nil token, got %+v", token)
			}
			oauthErr := requireGitHubTokenFailedError(t, err)
			if oauthErr.RawError == "" {
				t.Fatal("expected non-empty RawError")
			}
			if tt.wantRawPart != "" && !strings.Contains(oauthErr.RawError, tt.wantRawPart) {
				t.Fatalf("RawError = %q, want it to contain %q", oauthErr.RawError, tt.wantRawPart)
			}
			if stub.calls != 1 {
				t.Fatalf("transport calls = %d, want 1", stub.calls)
			}
		})
	}
}

func TestGitHubProviderExchangeToken_EmptyAccessTokenReturnsOAuthError(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty token object", body: `{}`},
		{name: "error field without access token", body: `{"error":"bad_verification_code"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := make(http.Header)
			header.Set("Content-Type", "application/json")
			stub := &githubStubTransport{
				statusCode: http.StatusOK,
				header:     header,
				body:       tt.body,
			}
			withGitHubStubTransport(t, stub)

			token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "test-code", nil)
			if token != nil {
				t.Fatalf("expected nil token, got %+v", token)
			}
			requireGitHubTokenFailedError(t, err)
			if stub.calls != 1 {
				t.Fatalf("transport calls = %d, want 1", stub.calls)
			}
		})
	}
}

func TestGitHubProviderExchangeToken_ValidTokenReturnsOAuthToken(t *testing.T) {
	header := make(http.Header)
	header.Set("Content-Type", "application/json; charset=utf-8")
	stub := &githubStubTransport{
		statusCode: http.StatusOK,
		header:     header,
		body:       `{"access_token":"gho_valid_token","token_type":"bearer","scope":"read:user user:email"}`,
	}
	withGitHubStubTransport(t, stub)

	token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "valid-code", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if token == nil {
		t.Fatal("expected token, got nil")
	}
	if token.AccessToken != "gho_valid_token" {
		t.Fatalf("AccessToken = %q, want gho_valid_token", token.AccessToken)
	}
	if token.TokenType != "bearer" {
		t.Fatalf("TokenType = %q, want bearer", token.TokenType)
	}
	if token.Scope != "read:user user:email" {
		t.Fatalf("Scope = %q, want read:user user:email", token.Scope)
	}
	if stub.calls != 1 {
		t.Fatalf("transport calls = %d, want 1", stub.calls)
	}
}

func TestGitHubProviderExchangeToken_AcceptsJSONSuffixContentType(t *testing.T) {
	header := make(http.Header)
	header.Set("Content-Type", "application/vnd.github+json")
	stub := &githubStubTransport{
		statusCode: http.StatusOK,
		header:     header,
		body:       `{"access_token":"gho_suffix_token","token_type":"bearer","scope":"read:user"}`,
	}
	withGitHubStubTransport(t, stub)

	token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "valid-code", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if token == nil || token.AccessToken != "gho_suffix_token" {
		t.Fatalf("unexpected token: %+v", token)
	}
}

func TestGitHubProviderExchangeToken_ReadErrorReturnsOAuthError(t *testing.T) {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	stub := &githubStubTransport{
		statusCode:  http.StatusOK,
		header:      header,
		bodyReadErr: errors.New("unexpected EOF"),
	}
	withGitHubStubTransport(t, stub)

	token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "test-code", nil)
	if token != nil {
		t.Fatalf("expected nil token, got %+v", token)
	}
	oauthErr := requireGitHubTokenFailedError(t, err)
	if oauthErr.RawError == "" {
		t.Fatal("expected non-empty RawError")
	}
}

func TestGitHubProviderExchangeToken_EmptyCodeReturnsOAuthErrorWithoutRequest(t *testing.T) {
	stub := &githubStubTransport{
		statusCode: http.StatusOK,
		body:       `{"access_token":"unused"}`,
	}
	withGitHubStubTransport(t, stub)

	token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "", nil)
	if token != nil {
		t.Fatalf("expected nil token, got %+v", token)
	}
	oauthErr := requireGitHubOAuthError(t, err)
	if oauthErr.Message == nil || oauthErr.Message.Key != msgInvalidCode {
		t.Fatalf("message = %+v, want key %q", oauthErr.Message, msgInvalidCode)
	}
	if stub.calls != 0 {
		t.Fatalf("transport calls = %d, want 0", stub.calls)
	}
}

func TestGitHubProviderExchangeToken_ConnectErrorReturnsConnectFailed(t *testing.T) {
	stub := &githubStubTransport{
		err: errors.New("dial tcp: connection refused"),
	}
	withGitHubStubTransport(t, stub)

	token, err := (&GitHubProvider{}).ExchangeToken(context.Background(), "test-code", nil)
	if token != nil {
		t.Fatalf("expected nil token, got %+v", token)
	}
	oauthErr := requireGitHubOAuthError(t, err)
	if oauthErr.Message == nil || oauthErr.Message.Key != msgConnectFailed {
		t.Fatalf("message = %+v, want key %q", oauthErr.Message, msgConnectFailed)
	}
	if got := oauthErr.Message.Params["provider"]; got != "GitHub" {
		t.Fatalf("message provider = %v, want GitHub", got)
	}
	if !strings.Contains(oauthErr.RawError, "connection refused") {
		t.Fatalf("RawError = %q, want it to contain connection refused", oauthErr.RawError)
	}
}
