package api

import (
	"bytes"
	"errors"
	"testing"

	"github.com/zero-agentic/harness/ai/api/apitest"
)

func TestAWSMessages(t *testing.T) {
	one := apitest.AWSMessage(map[string]string{":message-type": "event", ":event-type": "messageStop", ":content-type": "application/json"}, []byte(`{"stopReason":"end_turn"}`))
	two := apitest.AWSMessage(map[string]string{":message-type": "error", ":error-code": "InternalFailure", ":error-message": "Oops."}, nil)
	stream := append(bytes.Clone(one), two...)
	for n := 1; n <= len(stream); n++ {
		var got []awsMessage
		for m, err := range awsMessages(&chunks{stream, n}) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, m)
		}
		if len(got) != 2 || got[0].Type != "event" || got[0].Name != "messageStop" || string(got[0].Payload) != `{"stopReason":"end_turn"}` ||
			got[1].Type != "error" || got[1].Name != "InternalFailure" || got[1].Error != "Oops." {
			t.Fatalf("chunks of %d: %+v", n, got)
		}
	}
	// Any byte changed or missing breaks the message, never the reader.
	for i := range one {
		broken := bytes.Clone(one)
		broken[i] ^= 0x41
		for name, b := range map[string][]byte{"changed": broken, "cut off": one[:i]} {
			for m, err := range awsMessages(bytes.NewReader(b)) {
				if !errors.Is(err, errAWSMessage) {
					t.Fatalf("%s at %d: %+v, %v", name, i, m, err)
				}
			}
		}
	}
}
