package project

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// The limits of the output of the rehearsal that the CLI keeps.
const (
	// maxReportSize is the largest report that the CLI reads from the
	// standard output of the check mode.
	maxReportSize = 1 << 20
	// maxStderrSize is how much of the standard error of the check mode the
	// CLI keeps, counted from its end.
	maxStderrSize = 64 << 10
	// stderrTailLines is the number of the last lines of the standard error
	// that the CLI shows when there is no readable report.
	stderrTailLines = 20
)

// beforeV010URL is the page of Docs that tells how a site older than v0.10
// moves to the latest v0.10 patch.
const beforeV010URL = "https://docs.umono.dev/upgrading/before-v0-10/"

// olderThanV010 is the reason of a database failure of a database older
// than v0.10.
const olderThanV010 = "older_than_v0_10"

// The errors of a rehearsal. A caller tells them apart with errors.Is.
var (
	// ErrRehearsal is returned when the report of the rehearsal has a
	// failure other than a theme.
	ErrRehearsal = errors.New("the rehearsal of the new Umono did not pass; nothing was changed")
	// ErrNoReport is returned when the rehearsal wrote no readable report.
	ErrNoReport = errors.New("the rehearsal of the new Umono wrote no readable report; nothing was changed")
	// ErrDatabaseTooOld is returned when the report says that the database
	// is older than v0.10.
	ErrDatabaseTooOld = errors.New("the database is older than Umono v0.10; nothing was changed. Move the site to the latest v0.10 patch first: " + beforeV010URL)
)

// checkReport is the report that the check mode of a Umono binary writes to
// its standard output. Fields that the CLI does not know are ignored.
type checkReport struct {
	Version  string            `json:"version"`
	Passed   bool              `json:"passed"`
	Failures []json.RawMessage `json:"failures"`
}

// checkFailure is a failure of a report. Its kind is migration, theme or
// database. A kind that the CLI does not know is still a failure.
type checkFailure struct {
	Kind      string `json:"kind"`
	Migration string `json:"migration"`
	Error     string `json:"error"`
	Reason    string `json:"reason"`
}

// rehearse runs binaryPath, the verified new binary, with the argument check
// in projectDir, and reads the report that it writes to its standard output.
// The CLI ignores the theme failures of the report: it checks the installed
// themes itself. When no other failure is left, the rehearsal passed and the
// exit code is not looked at.
//
// A database older than v0.10 is ErrDatabaseTooOld, which names the page of
// Docs on moving to v0.10. Any other failure is ErrRehearsal, which lists
// the failures: a migration with its name and error, and a failure of a kind
// that the CLI does not know as it is. A missing or unreadable report is
// ErrNoReport, with the last lines of the standard error. There is no time
// limit: the site owner can stop the command.
func rehearse(projectDir, binaryPath string) error {
	fmt.Println("🧪 Rehearsing the upgrade with the new binary...")

	stdout := &limitedBuffer{limit: maxReportSize}
	stderr := &tailBuffer{limit: maxStderrSize}

	cmd := exec.Command(binaryPath, "check")
	cmd.Dir = projectDir
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return fmt.Errorf("could not run the new binary for the rehearsal: %w", runErr)
	}

	report, ok := readReport(stdout)
	if !ok {
		return noReport(runErr, stderr)
	}

	var failures []string
	for _, raw := range report.Failures {
		var f checkFailure
		if err := json.Unmarshal(raw, &f); err != nil {
			failures = append(failures, compact(raw))
			continue
		}

		switch {
		case f.Kind == "theme":
			continue
		case f.Kind == "database" && f.Reason == olderThanV010:
			return ErrDatabaseTooOld
		case f.Kind == "migration":
			failures = append(failures, fmt.Sprintf("migration %s: %s", f.Migration, f.Error))
		case f.Kind == "database":
			failures = append(failures, fmt.Sprintf("database: %s", f.Reason))
		default:
			failures = append(failures, compact(raw))
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf("%w\n  - %s", ErrRehearsal, strings.Join(failures, "\n  - "))
	}

	fmt.Println("✅ Rehearsal passed")
	return nil
}

// readReport parses the report in stdout. It reports false when stdout is
// larger than its limit or is not a JSON object.
func readReport(stdout *limitedBuffer) (checkReport, bool) {
	var report checkReport

	data := bytes.TrimSpace(stdout.buf.Bytes())
	if stdout.overflow || !bytes.HasPrefix(data, []byte("{")) {
		return report, false
	}

	if err := json.Unmarshal(data, &report); err != nil {
		return report, false
	}

	return report, true
}

// noReport returns the ErrNoReport of a check mode that ended with runErr,
// nil for the exit code 0, and wrote stderr.
func noReport(runErr error, stderr *tailBuffer) error {
	ended := "it exited with code 0"
	if runErr != nil {
		ended = runErr.Error()
	}

	lines := stderr.lastLines(stderrTailLines)
	if len(lines) == 0 {
		return fmt.Errorf("%w (%s); its standard error is empty", ErrNoReport, ended)
	}

	return fmt.Errorf("%w (%s); the last lines of its standard error:\n%s", ErrNoReport, ended, strings.Join(lines, "\n"))
}

// compact returns raw as one line of JSON.
func compact(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

// limitedBuffer keeps what is written to it up to limit bytes. Past the
// limit it keeps nothing more and sets overflow, but it does not fail the
// writer.
type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.overflow || b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

// tailBuffer keeps the last limit bytes that are written to it.
type tailBuffer struct {
	buf   []byte
	limit int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = b.buf[len(b.buf)-b.limit:]
	}
	return len(p), nil
}

// lastLines returns the last n lines that were written, without their line
// endings.
func (b *tailBuffer) lastLines(n int) []string {
	text := strings.TrimRight(string(b.buf), "\n")
	if text == "" {
		return nil
	}

	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
