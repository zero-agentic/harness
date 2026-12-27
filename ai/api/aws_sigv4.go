package api

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// AWSKeys are the access keys of an AWS identity, which sign its requests
// (Signature Version 4). Their JSON is the one AWS's tools give keys out
// in (credential_process).
type AWSKeys struct {
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	// SessionToken comes with keys that expire.
	SessionToken string `json:"SessionToken,omitempty"`
}

// Secret is k as Options.APIKey takes it.
func (k AWSKeys) Secret() string {
	b, _ := json.Marshal(k)
	return string(b)
}

// awsHeader is the header of a request to an AWS service with secret: an
// API key, sent as it is, or AWSKeys, which sign the request.
func awsHeader(secret, method, at string, body []byte, now time.Time) (http.Header, error) {
	h := http.Header{}
	if body != nil {
		h.Set("Content-Type", "application/json")
	}
	if !strings.HasPrefix(secret, "{") {
		if secret != "" {
			h.Set("Authorization", "Bearer "+secret)
		}
		return h, nil
	}
	var k AWSKeys
	if json.Unmarshal([]byte(secret), &k) != nil || k.AccessKeyID == "" || k.SecretAccessKey == "" {
		return nil, &ai.APIError{Kind: ai.ErrAuth, Message: "the AWS access keys cannot be read"}
	}
	u, err := url.Parse(at)
	if err != nil {
		return nil, err
	}
	signAWS(h, k, method, u, awsRegion(u.Hostname()), "bedrock", body, now)
	return h, nil
}

// awsRegionLabel is the part of an AWS host that names its region.
var awsRegionLabel = regexp.MustCompile(`(?:^|\.)([a-z]{2,}(?:-[a-z]+)+-\d+)(?:\.|$)`)

// awsRegion is the region in an AWS host; AWS's default, us-east-1, for the
// host of a proxy, which names none.
func awsRegion(host string) string {
	if m := awsRegionLabel.FindStringSubmatch(host); m != nil {
		return m[1]
	}
	return "us-east-1"
}

// signAWS signs a request to service in region with k, by the headers of h
// and those it adds: the date, and the session's token.
func signAWS(h http.Header, k AWSKeys, method string, u *url.URL, region, service string, body []byte, now time.Time) {
	now = now.UTC()
	date := now.Format("20060102")
	h.Set("X-Amz-Date", now.Format("20060102T150405Z"))
	if k.SessionToken != "" {
		h.Set("X-Amz-Security-Token", k.SessionToken)
	}
	signed := map[string]string{"host": u.Host}
	for name, v := range h {
		signed[strings.ToLower(name)] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
	}
	var names []string
	for name := range signed {
		names = append(names, name)
	}
	slices.Sort(names)
	var headers strings.Builder
	for _, name := range names {
		headers.WriteString(name + ":" + signed[name] + "\n")
	}
	list := strings.Join(names, ";")
	request := strings.Join([]string{method, awsPath(u), awsQuery(u), headers.String(), list, hexSHA256(body)}, "\n")
	scope := strings.Join([]string{date, region, service, "aws4_request"}, "/")
	key := []byte("AWS4" + k.SecretAccessKey)
	for _, part := range []string{date, region, service, "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	signature := hex.EncodeToString(hmacSHA256(key, strings.Join([]string{"AWS4-HMAC-SHA256", h.Get("X-Amz-Date"), scope, hexSHA256([]byte(request))}, "\n")))
	h.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+k.AccessKeyID+"/"+scope+", SignedHeaders="+list+", Signature="+signature)
}

// awsPath is the path of u as the signature has it: its segments, as they
// are sent, escaped once more.
func awsPath(u *url.URL) string {
	parts := strings.Split(cmp.Or(u.EscapedPath(), "/"), "/")
	for i, p := range parts {
		parts[i] = awsEscape(p)
	}
	return strings.Join(parts, "/")
}

// awsQuery is the query of u as the signature has it: sorted, and a space
// as %20.
func awsQuery(u *url.URL) string {
	var out []string
	for name, vs := range u.Query() {
		for _, v := range vs {
			out = append(out, awsEscape(name)+"="+awsEscape(v))
		}
	}
	slices.Sort(out)
	return strings.Join(out, "&")
}

func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}
