package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type flagParseError struct{ err error }

func (e *flagParseError) Error() string { return e.err.Error() }

func (e *flagParseError) Unwrap() error { return e.err }

func markFlagParseError(_ *cobra.Command, err error) error {
	return &flagParseError{err: err}
}

const defaultJSONUsage = "output raw JSON (the default for this command)"

func jsonByDefault(cmd *cobra.Command) *cobra.Command {
	cmd.Flags().Bool("json", false, defaultJSONUsage)
	return cmd
}

const codeUnsupported = "unsupported"

type codedError struct {
	code    string
	message string
}

func (e *codedError) Error() string { return e.message }

type errorLine struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Status  int    `json:"status,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

func WriteError(w io.Writer, ran *cobra.Command, args []string, err error) {
	if err == nil {
		return
	}
	text := ErrorText(err)
	if annotatesErrors(ran, args, err) {
		fmt.Fprintln(w, workflowCommand("error", text))
	} else {
		fmt.Fprintln(w, "error:", text)
	}
	if !jsonErrorRequested(ran, args, err) {
		return
	}
	detail := errorDetail{Message: text}
	var coded *codedError
	if e, ok := apiErrorOf(err); ok {
		detail.Status = e.status
		detail.Code = e.printableCode()
		detail.Message = strings.ReplaceAll(text, e.text, e.plain)
	} else if errors.As(err, &coded) && printableCodePattern.MatchString(coded.code) {
		detail.Code = coded.code
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(errorLine{Error: detail})
}

func writeWarning(w io.Writer, message string) error {
	message = strings.TrimSpace(sanitizeTerminal(message))
	if message == "" {
		return nil
	}
	_, err := io.WriteString(w, "warning: "+message+"\n")
	return err
}

type serverWarning struct{ Message string }

func (warning *serverWarning) UnmarshalJSON(data []byte) error {
	if json.Unmarshal(data, &warning.Message) == nil {
		return nil
	}
	var object struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &object) == nil {
		warning.Message = object.Message
	}
	return nil
}

func writeWarnings(w io.Writer, warnings []serverWarning) error {
	for _, warning := range warnings {
		if err := writeWarning(w, warning.Message); err != nil {
			return err
		}
	}
	return nil
}

func jsonErrorRequested(ran *cobra.Command, args []string, err error) bool {
	if ran == nil {
		return false
	}
	flag := ran.Flags().Lookup("json")
	if flag == nil {
		return false
	}
	if on, _ := strconv.ParseBool(flag.Value.String()); on {
		return true
	}
	var parseErr *flagParseError
	return errors.As(err, &parseErr) && argsRequestFlag(args, "json")
}

func argsRequestFlag(args []string, name string) bool {
	requested := false
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--"+name {
			requested = true
			continue
		}
		if value, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			if on, err := strconv.ParseBool(value); err == nil {
				requested = on
			}
		}
	}
	return requested
}
