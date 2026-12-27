package api

import (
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
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/zero-agentic/harness/ai"
)

// googleTokenServer gives out access tokens, numbered, that last seconds.
func googleTokenServer(t *testing.T, seconds int) (at string, asked *[]url.Values) {
	asked = new([]url.Values)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		*asked = append(*asked, r.PostForm)
		if r.PostForm.Get("refresh_token") == "revoked" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been revoked."}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":"token-%d","expires_in":%d,"token_type":"Bearer"}`, len(*asked), seconds)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, asked
}

func googleFileJSON(t *testing.T, f googleFile) string {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A service account asks for its token with a statement signed by its key,
// and uses the token until it is about to expire.
func TestGoogleServiceAccount(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		seconds, asks int
	}{{3600, 1}, {60, 2}} {
		at, asked := googleTokenServer(t, tt.seconds)
		secret := googleFileJSON(t, googleFile{Type: "service_account", TokenURI: at, ClientEmail: "bot@p.iam.gserviceaccount.com",
			PrivateKeyID: "k1", PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
		tokens := &googleTokens{}
		for range 2 {
			h, err := tokens.header(context.Background(), http.DefaultClient, secret)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(h.Get("Authorization"), "Bearer token-") || h.Get("X-Goog-Api-Key") != "" {
				t.Errorf("header: %v", h)
			}
		}
		if len(*asked) != tt.asks {
			t.Errorf("a token of %d s: asked %d times", tt.seconds, len(*asked))
		}
		parts := strings.Split((*asked)[0].Get("assertion"), ".")
		if len(parts) != 3 {
			t.Fatalf("asked with %v", (*asked)[0])
		}
		signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], signature); err != nil {
			t.Error(err)
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var c struct {
			Iss, Aud, Scope string
			Iat, Exp        int64
		}
		json.Unmarshal(claims, &c)
		if c.Iss != "bot@p.iam.gserviceaccount.com" || c.Aud != at || c.Scope != googleScope || c.Exp-c.Iat != 3600 {
			t.Errorf("claims: %s", claims)
		}
	}
}

// A person's credentials ask with their refresh token, and their requests
// name the project they are counted to.
func TestGoogleAuthorizedUser(t *testing.T) {
	at, asked := googleTokenServer(t, 3600)
	h, err := (&googleTokens{}).header(context.Background(), http.DefaultClient, googleFileJSON(t, googleFile{
		Type: "authorized_user", TokenURI: at, ClientID: "id", ClientSecret: "s", RefreshToken: "r", QuotaProject: "p-1"}))
	if err != nil {
		t.Fatal(err)
	}
	if h.Get("Authorization") != "Bearer token-1" || h.Get("X-Goog-User-Project") != "p-1" {
		t.Errorf("header: %v", h)
	}
	if f := (*asked)[0]; f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "r" || f.Get("client_id") != "id" {
		t.Errorf("asked with %v", f)
	}
}

// Credentials that do not work are a bad key, and stay out of the error.
func TestGoogleBadCredentials(t *testing.T) {
	at, _ := googleTokenServer(t, 3600)
	for name, secret := range map[string]string{
		"not JSON":       "{nope",
		"another kind":   googleFileJSON(t, googleFile{Type: "external_account"}),
		"no private key": googleFileJSON(t, googleFile{Type: "service_account", PrivateKey: "SECRET"}),
		"revoked":        googleFileJSON(t, googleFile{Type: "authorized_user", TokenURI: at, RefreshToken: "revoked", ClientSecret: "SECRET"}),
	} {
		_, err := (&googleTokens{}).header(context.Background(), http.DefaultClient, secret)
		if !errors.Is(err, ai.ErrAuth) || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
