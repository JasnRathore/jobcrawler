package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

// ANSI color codes. They are applied only when the output is an attached
// terminal and NO_COLOR is unset, so redirected output and tests stay plain.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

func colorsEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if force := os.Getenv("CLICOLOR_FORCE"); force != "" && force != "0" {
		return true
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

type colorizer struct {
	enabled bool
}

func newColorizer(w io.Writer) colorizer {
	return colorizer{enabled: colorsEnabled(w)}
}

func (c colorizer) wrap(code, s string) string {
	if !c.enabled {
		return s
	}
	return code + s + ansiReset
}

func (c colorizer) bold(s string) string   { return c.wrap(ansiBold, s) }
func (c colorizer) dim(s string) string    { return c.wrap(ansiDim, s) }
func (c colorizer) red(s string) string    { return c.wrap(ansiRed, s) }
func (c colorizer) green(s string) string  { return c.wrap(ansiGreen, s) }
func (c colorizer) yellow(s string) string { return c.wrap(ansiYellow, s) }
func (c colorizer) cyan(s string) string   { return c.wrap(ansiCyan, s) }

var flagTokenPattern = regexp.MustCompile(`(--[a-zA-Z0-9-]+)`)

// colorFlagUsages colors the flag tokens in Cobra's flag usage block while
// leaving the descriptions uncolored.
func colorFlagUsages(c colorizer, usages string) string {
	if !c.enabled {
		return usages
	}
	return flagTokenPattern.ReplaceAllString(usages, ansiGreen+"$1"+ansiReset)
}

// coloredHelp renders the command help with colored headings, command names,
// and flag tokens. Plain output is unchanged when colors are disabled.
func coloredHelp(cmd *cobra.Command, _ []string) {
	out := cmd.OutOrStdout()
	c := newColorizer(out)

	title := strings.TrimSpace(cmd.Short)
	if title != "" {
		fmt.Fprintln(out, c.bold(title))
	}
	if long := strings.TrimSpace(cmd.Long); long != "" {
		fmt.Fprintln(out)
		fmt.Fprintln(out, long)
	}
	fmt.Fprintln(out)

	fmt.Fprintln(out, c.cyan("Usage:"))
	fmt.Fprintf(out, "  %s\n", cmd.UseLine())

	if cmd.HasAvailableSubCommands() {
		width := 0
		for _, sub := range cmd.Commands() {
			if sub.IsAvailableCommand() && len(sub.Name()) > width {
				width = len(sub.Name())
			}
		}
		fmt.Fprintln(out, c.cyan("Commands:"))
		for _, sub := range cmd.Commands() {
			if !sub.IsAvailableCommand() {
				continue
			}
			padding := strings.Repeat(" ", width-len(sub.Name()))
			fmt.Fprintf(out, "  %s%s  %s\n", c.green(sub.Name()), padding, sub.Short)
		}
	}

	if cmd.HasAvailableLocalFlags() {
		fmt.Fprintln(out, c.cyan("Flags:"))
		fmt.Fprint(out, colorFlagUsages(c, cmd.LocalFlags().FlagUsages()))
	}

	if strings.TrimSpace(cmd.Example) != "" {
		fmt.Fprintln(out, c.cyan("Examples:"))
		fmt.Fprintln(out, strings.TrimRight(cmd.Example, "\n"))
	}
}

// colorLogWriter colors log lines by their content when logging to a terminal.
type colorLogWriter struct {
	out     io.Writer
	enabled bool
}

func (w colorLogWriter) Write(p []byte) (int, error) {
	if !w.enabled {
		return w.out.Write(p)
	}
	line := strings.TrimRight(string(p), "\r\n")
	lower := strings.ToLower(line)
	code := ""
	switch {
	case strings.Contains(lower, "error"), strings.Contains(lower, "failed"),
		strings.Contains(lower, "warning"), strings.Contains(lower, "stopped"),
		strings.Contains(lower, "exhausted"), strings.Contains(lower, "interrupted"):
		code = ansiYellow
	case strings.Contains(lower, "gone"), strings.Contains(lower, "evicted"),
		strings.Contains(lower, "completed"), strings.Contains(lower, "indexed"):
		code = ansiGreen
	case strings.Contains(lower, "found"), strings.Contains(lower, "connected"),
		strings.Contains(lower, "resuming"), strings.Contains(lower, "started"):
		code = ansiCyan
	}
	if code == "" {
		if _, err := w.out.Write([]byte(line + "\n")); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if _, err := w.out.Write([]byte(code + line + ansiReset + "\n")); err != nil {
		return 0, err
	}
	return len(p), nil
}