package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"omniharness/internal/fault"
	"omniharness/internal/gateway"
)

// Every gateway failure names the model and the endpoint, because those are
// what a person changes.
func TestGatewayFaultNamesTheModelAndTheEndpoint(t *testing.T) {
	const endpoint = "http://127.0.0.1:20128"
	cases := []struct {
		name   string
		err    error
		want   []string
		action string
	}{
		{"rate limit", &gateway.Error{Kind: gateway.KindRateLimit, Status: 429, Message: "429"},
			[]string{"auto/best-free", endpoint, "429"}, "wait a minute"},
		{"refused key", &gateway.Error{Kind: gateway.KindAuth, Status: 401, Message: "401"},
			[]string{"auto/best-free", endpoint, "refused the key"}, "doctor"},
		{"timeout", &gateway.Error{Kind: gateway.KindTimeout, Message: "context deadline exceeded"},
			[]string{"auto/best-free", endpoint, "in time"}, "doctor"},
		{"dropped stream", &gateway.Error{Kind: gateway.KindNetwork, Message: "unexpected EOF"},
			[]string{"auto/best-free", "stopped early"}, "retry"},
		{"gateway down", &gateway.Error{Kind: gateway.KindNetwork, Message: "dial tcp: refused"},
			[]string{"auto/best-free", endpoint, "could not reach"}, "start OmniRoute"},
		{"server error", &gateway.Error{Kind: gateway.KindServer, Status: 503, Message: "503"},
			[]string{endpoint, "HTTP 503", "auto/best-free"}, "unhealthy"},
		{"bad request", &gateway.Error{Kind: gateway.KindBadRequest, Status: 400, Message: "400"},
			[]string{endpoint, "rejected the request", "auto/best-free"}, "setup"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := gatewayFault(tc.err, "auto/best-free", endpoint)
			msg := err.Error()
			if strings.Contains(msg, "\n") {
				t.Fatalf("more than one line: %q", msg)
			}
			for _, want := range tc.want {
				if !strings.Contains(msg, want) {
					t.Fatalf("message %q is missing %q", msg, want)
				}
			}
			if !strings.Contains(msg, tc.action) {
				t.Fatalf("message %q has no action %q", msg, tc.action)
			}
		})
	}
}

// With no model named, the sentence is about the gateway, not a model.
func TestGatewayFaultWithoutAModelNamesTheGateway(t *testing.T) {
	err := gatewayFault(&gateway.Error{Kind: gateway.KindNetwork, Message: "dial tcp: refused"}, "", "http://127.0.0.1:20128")
	if !strings.Contains(err.Error(), "OmniRoute is not answering at http://127.0.0.1:20128") {
		t.Fatalf("message = %q", err.Error())
	}
	if strings.Contains(err.Error(), "the model") {
		t.Fatalf("a missing model was named as one: %q", err.Error())
	}
}

// A plain deadline is the same sentence as a gateway timeout.
func TestGatewayFaultHandlesAPlainDeadline(t *testing.T) {
	err := gatewayFault(context.DeadlineExceeded, "auto/cheap", "http://127.0.0.1:20128")
	if !strings.Contains(err.Error(), "auto/cheap") || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("message = %q", err.Error())
	}
}

// The default output is one line; --verbose adds the full error under it.
func TestPrintErrorShowsTheDetailOnlyWhenVerbose(t *testing.T) {
	cause := errors.New("dial tcp 127.0.0.1:20128: connectex: No connection could be made")
	err := fault.Wrap(cause, "OmniRoute is not running at http://127.0.0.1:20128", "start OmniRoute, then retry")

	fault.SetVerbose(false)
	t.Cleanup(func() { fault.SetVerbose(false) })
	var short bytes.Buffer
	PrintError(&short, err)
	if strings.Contains(short.String(), "connectex") {
		t.Fatalf("the detail leaked without --verbose:\n%s", short.String())
	}
	if !strings.Contains(short.String(), "error: OmniRoute is not running") {
		t.Fatalf("short output = %q", short.String())
	}

	fault.SetVerbose(true)
	var long bytes.Buffer
	PrintError(&long, err)
	if !strings.Contains(long.String(), "detail:") || !strings.Contains(long.String(), "connectex") {
		t.Fatalf("--verbose did not carry the full error:\n%s", long.String())
	}
}
