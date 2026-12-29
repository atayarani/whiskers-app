package vault

import (
	"regexp"
	"strconv"
	"strings"
)

// Failure kinds group recorded fetch failures by what the user can do about them.
const (
	FailureGone      = "gone"      // the page was removed
	FailureDomain    = "domain"    // the host name does not exist
	FailureBlocked   = "blocked"   // the site refuses automated requests
	FailureSignIn    = "sign-in"   // the page needs an account
	FailurePrivate   = "private"   // a private network address, which Whiskers does not fetch
	FailureFiltered  = "filtered"  // a DNS filter blocks the site on this network
	FailureTemporary = "temporary" // a later retry can work
	FailureOther     = "other"
)

const filteredHostText = "host name blocked by a DNS filter"

var httpStatusText = regexp.MustCompile(`\bHTTP (\d{3})\b`)

// FailureKind reads the text of a failure record. It also knows the messages of the earlier Python
// tools, so that old records do not need a new request.
func FailureKind(reason string) string {
	if match := httpStatusText.FindStringSubmatch(reason); match != nil {
		code, _ := strconv.Atoi(match[1])
		switch {
		case confirmedBrokenStatus(code):
			return FailureGone
		case code == 401 || code == 407:
			return FailureSignIn
		case code == 403 || code == 405:
			return FailureBlocked
		case code == 408 || code == 425 || code == 429 || code >= 500:
			return FailureTemporary
		}
		return FailureOther
	}
	text := strings.ToLower(reason)
	for _, group := range []struct {
		kind    string
		phrases []string
	}{
		{FailureFiltered, []string{"dns filter"}},
		{FailurePrivate, []string{"network safety policy"}},
		{FailureDomain, []string{"host name not found", "nodename nor servname", "name or service not known"}},
		{FailureTemporary, []string{"timed out", "could not connect", "unreachable", "connection refused", "disconnected", "connection reset"}},
	} {
		for _, phrase := range group.phrases {
			if strings.Contains(text, phrase) {
				return group.kind
			}
		}
	}
	return FailureOther
}

// toolSection matches only text that Whiskers or the earlier Python tools wrote into a failure
// record: a heading with a timestamp, then one line or one complete Python traceback. Other text is
// the user's.
var toolSection = func() *regexp.Regexp {
	const (
		eol       = `\r?\n`
		end       = `(?:\r?\n|\z)`
		traceback = `Traceback \(most recent call last\):` + eol + `(?:[ \t][^\r\n]*` + eol + `)+(?:(?:[A-Za-z_]\w*\.)+[A-Z]\w*|socket\.(?:gaierror|herror|timeout)|\w*(?:Error|Exception|Exit|Interrupt))(?::[^\r\n]*)?` + end
		chain     = eol + `(?:The above exception was the direct cause of the following exception|During handling of the above exception, another exception occurred):` + eol + eol
	)
	return regexp.MustCompile(`(?m)^## (Fetch failed|Enricher response missing) \([0-9T:.+Z-]+\)` + eol + eol +
		`(` + traceback + `(?:` + chain + traceback + `)*|[^\r\n]+` + end + `)`)
}()

func stripFailureStamps(body string) string { return toolSection.ReplaceAllString(body, "") }

// lastFailure returns the reason of the latest fetch failure in a record.
func lastFailure(managed string) string {
	reason := ""
	for _, match := range toolSection.FindAllStringSubmatch(managed, -1) {
		if match[1] == "Fetch failed" {
			lines := strings.Split(strings.TrimSpace(match[2]), "\n")
			reason = cleanSingleLine(lines[len(lines)-1], 400)
		}
	}
	return reason
}
