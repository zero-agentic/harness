package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zero-agentic/harness/ai"
)

// The signatures are those of AWS's own SDK for Go (aws/signer/v4), and
// the first the one of AWS's documentation.
func TestSignAWS(t *testing.T) {
	k := AWSKeys{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	u, _ := url.Parse("https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08")
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded; charset=utf-8"}}
	signAWS(h, k, "GET", u, "us-east-1", "iam", nil, time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC))
	const want = "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, " +
		"SignedHeaders=content-type;host;x-amz-date, Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7"
	if got := h.Get("Authorization"); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}

func TestAWSHeader(t *testing.T) {
	const at = "https://bedrock-runtime.eu-west-1.amazonaws.com/model/anthropic.claude-opus-5-6-v1%3A0/converse-stream"
	now := time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC)
	h, err := awsHeader("bedrock-api-key-x", "POST", at, []byte("{}"), now)
	if err != nil || h.Get("Authorization") != "Bearer bedrock-api-key-x" || h.Get("X-Amz-Date") != "" {
		t.Errorf("an API key: %v, %v", h, err)
	}
	keys := AWSKeys{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "SECRET", SessionToken: "tok/en+x=="}
	h, err = awsHeader(keys.Secret(), "POST", at, []byte("{}"), now)
	if err != nil || h.Get("X-Amz-Security-Token") != "tok/en+x==" || h.Get("X-Amz-Date") != "20261227T010203Z" ||
		!strings.Contains(h.Get("Authorization"), "/20261227/eu-west-1/bedrock/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token, ") {
		t.Errorf("access keys: %v, %v", h, err)
	}
	if _, err := awsHeader(`{"AccessKeyId":"AKIDEXAMPLE"}`, "POST", at, nil, now); !errors.Is(err, ai.ErrAuth) {
		t.Errorf("half of the keys: %v", err)
	}
}

func TestAWSRegion(t *testing.T) {
	for host, want := range map[string]string{
		"bedrock-runtime.us-west-2.amazonaws.com":                        "us-west-2",
		"bedrock-runtime-fips.us-gov-west-1.amazonaws.com":               "us-gov-west-1",
		"bedrock-runtime.cn-north-1.amazonaws.com.cn":                    "cn-north-1",
		"vpce-0a1b-2c.bedrock-runtime.ap-southeast-2.vpce.amazonaws.com": "ap-southeast-2",
		"bedrock.example.com":                                            "us-east-1",
	} {
		if got := awsRegion(host); got != want {
			t.Errorf("%s: %s", host, got)
		}
	}
}
