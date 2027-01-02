package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type outputWriter struct {
	writer io.Writer
	err    error
}

func (w *outputWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *outputWriter) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func (w *outputWriter) println(args ...any) {
	_, _ = fmt.Fprintln(w, args...)
}

// ExitError carries a command exit code. An empty message is a diagnostic
// report code (1), not a usage or connection error.
type ExitError struct {
	Code    int
	Message string
}

func (e *ExitError) Error() string { return e.Message }

// WriteJSON encodes an automation-friendly report without HTML escaping.
func WriteJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return 2
}

// ReportError writes a safe error to stderr when it is not a silent report code.
func ReportError(err error) string {
	if err == nil {
		return ""
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		if exitErr.Message == "" {
			return ""
		}
		return SanitizeMessage(exitErr.Message)
	}
	return SanitizeMessage(err.Error())
}
