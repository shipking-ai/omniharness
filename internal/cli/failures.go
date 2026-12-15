package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"omniharness/internal/fault"
	"omniharness/internal/gateway"
)

// PrintError writes one failure the way a person reads it: the sentence and the
// action on one line. The full error follows only when --verbose or
// OMNIHARNESS_DEBUG=1 asked for it, so the default output stays short.
func PrintError(w io.Writer, err error) {
	if err == nil {
		return
	}
	var f *fault.Fault
	if errors.As(err, &f) {
		fmt.Fprintln(w, "error:", f.Error())
		if fault.Verbose() && f.Detail != nil {
			fmt.Fprintln(w, "detail:", f.Detail.Error())
		}
		return
	}
	fmt.Fprintln(w, "error:", err)
}

// gatewayFault turns a gateway failure into one sentence and one action. It
// names the model and the endpoint, because those are what a person changes.
func gatewayFault(err error, model, endpoint string) error {
	if err == nil {
		return nil
	}
	subject := model
	if subject == "" {
		subject = "the gateway"
	}
	var ge *gateway.Error
	if errors.As(err, &ge) {
		switch ge.Kind {
		case gateway.KindAuth:
			return fault.Wrap(err, fmt.Sprintf("OmniRoute refused the key for %s at %s", subject, endpoint),
				"check the key with `omniharness doctor`")
		case gateway.KindRateLimit:
			return fault.Wrap(err, fmt.Sprintf("%s is rate limited at %s (HTTP 429)", subject, endpoint),
				"wait a minute, or pick another model with `omniharness setup`")
		case gateway.KindTimeout:
			return fault.Wrap(err, fmt.Sprintf("%s did not answer at %s in time", subject, endpoint),
				"check the gateway with `omniharness doctor`, then retry")
		case gateway.KindServer:
			return fault.Wrap(err, fmt.Sprintf("%s answered HTTP %d for %s", endpoint, ge.Status, subject),
				"the gateway is unhealthy; retry in a minute")
		case gateway.KindBadRequest:
			return fault.Wrap(err, fmt.Sprintf("%s rejected the request for %s (HTTP %d)", endpoint, subject, ge.Status),
				"pick another model with `omniharness setup`")
		case gateway.KindNetwork:
			if isDroppedStream(err) {
				return fault.Wrap(err, fmt.Sprintf("the reply from %s stopped early", subject),
					"retry; if it repeats, pick another model with `omniharness setup`")
			}
			if model == "" {
				return fault.Wrap(err, fmt.Sprintf("OmniRoute is not answering at %s", endpoint),
					"start OmniRoute, then retry")
			}
			return fault.Wrap(err, fmt.Sprintf("%s could not reach %s", subject, endpoint),
				"start OmniRoute, then retry")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fault.Wrap(err, fmt.Sprintf("%s did not answer at %s in time", subject, endpoint),
			"check the gateway with `omniharness doctor`, then retry")
	}
	return fault.Wrap(err, fmt.Sprintf("%s failed at %s", subject, endpoint),
		"run `omniharness doctor` for the detail")
}

// isDroppedStream spots a reply that ended in the middle: the connection closed
// before the stream said it was done.
func isDroppedStream(err error) bool {
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"unexpected eof", "stream", "connection reset", "broken pipe"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// configFault is a config file that cannot be read or parsed.
func configFault(err error, path string) error {
	return fault.Wrap(err, fmt.Sprintf("the config at %s cannot be read", path),
		"fix the file or delete it, then run `omniharness setup`")
}

// storeFault is a data directory that cannot be opened.
func storeFault(err error, dir string) error {
	return fault.Wrap(err, fmt.Sprintf("the data directory %s cannot be opened", dir),
		"check the folder is writable, then run `omniharness doctor`")
}

// mcpFault is an MCP server that did not start.
func mcpFault(err error, name string) error {
	return fault.Wrap(err, fmt.Sprintf("MCP server %q did not start", name),
		"check its command in the config, then run `omniharness plugins`")
}
