package api

import (
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// Google Cloud takes an access token, which lasts about an hour, for the
// credentials file of a service account (a signed statement, RFC 7523) or
// of a person (gcloud auth application-default login, a refresh token).

const (
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleScope    = "https://www.googleapis.com/auth/cloud-platform"
	// tokenWait bounds a request for an access token.
	tokenWait = 30 * time.Second
	// tokenLeft is what a kept token must still last to be used.
	tokenLeft = 5 * time.Minute
)

// googleFile is a Google credentials file.
type googleFile struct {
	Type         string `json:"type"`
	TokenURI     string `json:"token_uri"`
	ClientEmail  string `json:"client_email"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RefreshToken string `json:"refresh_token"`
	QuotaProject string `json:"quota_project_id"`
}

type googleToken struct {
	value   string
	expires time.Time
}

// googleTokens keeps the access tokens of credentials files by a hash of
// the file.
type googleTokens struct {
	mu   sync.Mutex
	kept map[[sha256.Size]byte]googleToken
}

// header is the header of a request to Vertex AI with secret: an API key,
// or a credentials file, for which it gets an access token.
func (t *googleTokens) header(ctx context.Context, hc *http.Client, secret string) (http.Header, error) {
	if !strings.HasPrefix(secret, "{") {
		return googleKeyHeader(secret), nil
	}
	var f googleFile
	if err := json.Unmarshal([]byte(secret), &f); err != nil {
		return nil, badGoogleFile("not JSON")
	}
	token, err := t.get(ctx, hc, sha256.Sum256([]byte(secret)), f)
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	if f.QuotaProject != "" {
		h.Set("X-Goog-User-Project", f.QuotaProject)
	}
	return h, nil
}

func (t *googleTokens) get(ctx context.Context, hc *http.Client, file [sha256.Size]byte, f googleFile) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if k := t.kept[file]; time.Until(k.expires) > tokenLeft {
		return k.value, nil
	}
	k, err := newGoogleToken(ctx, hc, f)
	if err != nil {
		return "", err
	}
	if t.kept == nil {
		t.kept = map[[sha256.Size]byte]googleToken{}
	}
	t.kept[file] = k
	return k.value, nil
}

// newGoogleToken asks Google for an access token for f.
func newGoogleToken(ctx context.Context, hc *http.Client, f googleFile) (googleToken, error) {
	at := cmp.Or(f.TokenURI, googleTokenURL)
	now := time.Now()
	form := url.Values{}
	switch f.Type {
	case "service_account":
		statement, err := googleStatement(f, at, now)
		if err != nil {
			return googleToken{}, err
		}
		form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
		form.Set("assertion", statement)
	case "authorized_user":
		form.Set("grant_type", "refresh_token")
		form.Set("client_id", f.ClientID)
		form.Set("client_secret", f.ClientSecret)
		form.Set("refresh_token", f.RefreshToken)
	default:
		return googleToken{}, badGoogleFile("neither a service account's nor a person's")
	}
	ctx, cancel := context.WithTimeout(ctx, tokenWait)
	defer cancel()
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	data, err := retried(ctx, func() ([]byte, bool, error) {
		return requestOnce(ctx, hc, http.MethodPost, at, header, []byte(form.Encode()))
	})
	if ae, ok := errors.AsType[*ai.APIError](err); ok && ae.Status < http.StatusInternalServerError && ae.Kind != ai.ErrRate {
		return googleToken{}, &ai.APIError{Kind: ai.ErrAuth, Status: ae.Status, Message: "Google did not accept the credentials: " + ae.Message}
	}
	if err != nil {
		return googleToken{}, err
	}
	var got struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if json.Unmarshal(data, &got) != nil || got.AccessToken == "" {
		return googleToken{}, &ai.APIError{Kind: ai.ErrBadAnswer, Message: "Google answered without an access token"}
	}
	return googleToken{got.AccessToken, now.Add(time.Duration(got.ExpiresIn) * time.Second)}, nil
}

// googleStatement is the statement of the service account of f, signed
// with its key, that asks for an access token at audience.
func googleStatement(f googleFile, audience string, now time.Time) (string, error) {
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return "", badGoogleFile("no private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok {
		return "", badGoogleFile("its private key cannot be read")
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": f.PrivateKeyID})
	claims, _ := json.Marshal(map[string]any{
		"iss": f.ClientEmail, "scope": googleScope, "aud": audience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	said := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(said))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return said + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// badGoogleFile is the error of a credentials file the harness cannot use.
func badGoogleFile(why string) error {
	return &ai.APIError{Kind: ai.ErrAuth, Message: "the Google credentials file: " + why}
}
