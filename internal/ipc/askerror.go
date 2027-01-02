package ipc

// A failed model call does not arrive as a sentence. Gemini returns "Error 429, Message: You exceeded your current quota... Status: RESOURCE_EXHAUSTED, Details: [map[@type:type.googleapis.com/google.rpc.QuotaFailure ...]]" — a thousand characters of Go-formatted JSON, a URL and a stack of map literals. Handed to the window as the answer, it filled the panel and pushed the rest of the conversation off screen. Everything here turns one of those into the one line a person would say out loud, and keeps the provider's own message beside it for the log.

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"regexp"
	"strings"

	"june/internal/agent"
	"june/internal/codejob"
	"june/internal/util"

	"google.golang.org/genai"
)

// The sentences a failed ask can read as. Each says what happened and, where there is something to do about it, what to do; none carries a URL, a status code or any of the provider's own JSON. Nor does any send the person to a terminal, a file or a variable name: the window has a key box in Settings → Models and accounts and in setup, and a lapsed login is signed back into in the provider's own app, which is where these point.
const (
	askQuotaSpent           = "Today's free Gemini requests are used up. It works again tomorrow, or now on another brain."
	askTooFast              = "That is too many requests in a row. Give it a moment, then ask again."
	askOverloaded           = "Every model is busy right now. Ask again in a moment."
	askKeyRefused           = "The key for this brain was refused. Check it in Settings → Models and accounts, then ask again."
	askNoKey                = "Gemini has no key on this computer. Add a free one in Settings → Models and accounts, or pick another brain."
	askMalformed            = "The model turned the question down as malformed. Try asking it another way."
	askTooLong              = "That took too long and was given up on. Ask again, or ask for less at once."
	askStopped              = "That question was stopped before it was answered."
	askLocalDown            = "The model server on this computer is not answering. Start it, then ask again."
	stepNoTool              = "No coding tool is installed that June can use for this."
	stepNoSandbox           = "This computer blocks June's coding jobs. To fix it: code.claude.com/docs/en/sandbox-troubleshooting"
	stepBadTool             = "June cannot use the coding tool on this computer as it is. Update it, then try again."
	stepNoRepo              = "That project's folder is not a repository June can work in."
	askNoNetwork            = "June cannot reach the model: this computer has no internet, or the model's service is not answering. Check the connection, then ask again."
	askLoggedOut            = "This brain's login has expired. Open its app and sign in again, or pick another brain."
	askLoggedOutChatGPT     = "Your ChatGPT login has expired. Open the Codex app and sign in again, or pick another brain."
	askLoggedOutClaude      = "Your Claude login has expired. Open Claude Code and sign in again, or pick another brain."
	askLoggedOutAntigravity = "Your Antigravity login has expired. Open Antigravity and sign in again, or pick another brain."
	askNoAnswer             = "The model ended its turn without an answer. Ask again, or pick another brain."
	askNoBrain              = "No brain can answer right now. Add a Gemini key or sign in to one in Settings → Models and accounts."
	askNotInstalled         = "June cannot find this brain's program. If you just installed it, quit June and open it again."
	askUnexplained          = "That ask failed for a reason June did not recognise. Ask again, or pick another brain."
)

// statusInText finds the HTTP status a provider named in a plain error string, for the paths that return no typed API error: another brain's HTTP client, and any error whose typed cause was flattened to text on the way here. It only reads a number that follows a word saying it is one, so a model name or a byte count is never mistaken for a status.
var statusInText = regexp.MustCompile(`(?i)\b(?:error|status|code|http)\b\W{0,3}(\d{3})\b`)

// AskErrorText turns a failed model call into what the window shows and what the log keeps. Input: the error a model call returned, wrapped or not. Output: sentence, one line a person would say out loud — never longer than 120 characters, never a URL, a status code or a stack of map literals — and detail, the error's whole text unchanged. A nil error gives two empty strings.
func AskErrorText(err error) (sentence, detail string) {
	if err == nil {
		return "", ""
	}
	detail = err.Error()
	return askSentence(err, detail), detail
}

// AskSentence is the sentence on its own, for a caller that shows the line and logs the error itself — the /ask error event, which is what the window draws. Input: the error a model call returned. Output: the sentence, and "" for a nil error.
func AskSentence(err error) string {
	sentence, _ := AskErrorText(err)
	return sentence
}

// askSentence picks the sentence for one failed call. Input: the error and its text. Output: the sentence. The context cases are read first, because a cancelled or timed-out call can carry a provider's half-written message that would otherwise be read as the reason.
func askSentence(err error, text string) string {
	var server *agent.OwnerError
	if errors.As(err, &server) {
		return server.Say
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return askTooLong
	case errors.Is(err, context.Canceled):
		return askStopped
	}
	// Read before the status: an expired CLI login can carry the 401 it came back with, which reads as a refused API key these brains do not have. The text is matched too, for a stored error that is text alone; an expired Claude login and an empty agy turn both used to show as "That ask failed" (2026-10-03).
	if errors.Is(err, agent.ErrLoggedOut) || util.ContainsAny(text, agent.ErrLoggedOut.Error()) {
		return loggedOutSentence(text)
	}
	// A brain whose command line is not on June's PATH, most often one installed after June started. June re-reads Windows' Path before each ask (see Server.Ask), so this is what is left when even that has not found it.
	if errors.Is(err, exec.ErrNotFound) || util.ContainsAny(text, exec.ErrNotFound.Error()) {
		return askNotInstalled
	}
	if errors.Is(err, agent.ErrNoAnswer) || util.ContainsAny(text, "returned no text") {
		return askNoAnswer
	}
	// With no Gemini key the router offers nobody on a machine with no CLI signed in, and its error had no sentence of its own, so it showed as "That ask failed".
	if errors.Is(err, agent.ErrNoProvider) || util.ContainsAny(text, agent.ErrNoProvider.Error()) {
		return askNoBrain
	}
	if code := askStatus(err, text); code != 0 {
		switch code {
		case 429:
			// RESOURCE_EXHAUSTED is the free tier's day being spent; a bare 429 is the per-minute rate, which comes back on its own.
			if util.ContainsAny(text, "resource_exhausted", "quota") {
				return askQuotaSpent
			}
			return askTooFast
		case 503, 502, 500:
			return askOverloaded
		case 401, 403:
			return askKeyRefused
		case 400, 404, 422:
			return askMalformed
		}
	}
	if localRefused(err) {
		return askLocalDown
	}
	if noNetwork(err, text) {
		return askNoNetwork
	}
	// Read before the timeout words: genai's missing-key error prints its whole ClientConfig, which contains "Timeout:(*time.Duration)(nil)", and was shown as "took too long".
	if util.ContainsAny(text, "api key is required") {
		return askNoKey
	}
	if util.ContainsAny(text, "context deadline exceeded", "deadline exceeded", "timed out", "timeout") {
		return askTooLong
	}
	if util.ContainsAny(text, "context canceled", "context cancelled") {
		return askStopped
	}
	return askUnexplained
}

// loggedOutSentence names the provider whose login lapsed, and the app it is signed back into, from the text of an ErrLoggedOut. Each brain's error names itself right after ErrLoggedOut's own words ("…: codex login…", "…: claude: …", "…: agy: …"), so that is where it is read, rather than anywhere in the text, where an Antigravity error can name a Claude model it was running. Input: the error's text. Output: the sentence, or the one that names no provider when the text names none June knows.
func loggedOutSentence(text string) string {
	_, after, ok := strings.Cut(text, agent.ErrLoggedOut.Error())
	if !ok {
		return askLoggedOut
	}
	after = strings.ToLower(strings.TrimLeft(after, ": "))
	switch {
	case strings.HasPrefix(after, "codex"):
		return askLoggedOutChatGPT
	case strings.HasPrefix(after, "claude"):
		return askLoggedOutClaude
	case strings.HasPrefix(after, "agy"), strings.HasPrefix(after, "antigravity"):
		return askLoggedOutAntigravity
	}
	return askLoggedOut
}

// askStatus reads the HTTP status a failed call came back with. Input: the error and its text. Output: the status code, or 0 when the failure named none. The SDK returns its API error by value and callers wrap it, so both forms are asked for before the text is read.
func askStatus(err error, text string) int {
	var byValue genai.APIError
	if errors.As(err, &byValue) && byValue.Code != 0 {
		return byValue.Code
	}
	var byPointer *genai.APIError
	if errors.As(err, &byPointer) && byPointer != nil && byPointer.Code != 0 {
		return byPointer.Code
	}
	if m := statusInText.FindStringSubmatch(text); m != nil {
		code := 0
		for _, digit := range m[1] {
			code = code*10 + int(digit-'0')
		}
		return code
	}
	return 0
}

// localRefused reports whether the call was to an address on this computer and found nobody there, which is a model server that is not running and has nothing to do with the internet. Input: the error. Output: true for a dial to a loopback address that failed.
func localRefused(err error) bool {
	var op *net.OpError
	if !errors.As(err, &op) {
		return false
	}
	addr, ok := op.Addr.(*net.TCPAddr)
	return ok && addr.IP.IsLoopback()
}

// StepSentence names why a step June took for the owner failed, for the page and the notice. Input: the error of the step's ask or of starting its coding job. Output: one plain sentence, or "" when the failure is of no kind this file knows, so the caller says only that it could not be done. A coding job that cannot start says whether no coding tool is installed, the one there cannot be used or the folder cannot be worked in.
func StepSentence(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, codejob.ErrNoSandbox) {
		return stepNoSandbox
	}
	if errors.Is(err, codejob.ErrBadRequest) {
		if errors.Is(err, exec.ErrNotFound) {
			return stepNoTool
		}
		if errors.Is(err, codejob.ErrTool) {
			return stepBadTool
		}
		return stepNoRepo
	}
	if said := AskSentence(err); said != askUnexplained {
		return said
	}
	return ""
}

// noNetwork reports whether the call never reached the provider at all. Input: the error and its text. Output: true for a dial, DNS or connection failure, whether it arrived as one of net's own types or only as text.
func noNetwork(err error, text string) bool {
	var dns *net.DNSError
	var op *net.OpError
	if errors.As(err, &dns) || errors.As(err, &op) {
		return true
	}
	return util.ContainsAny(text, "no such host", "connection refused", "network is unreachable", "no route to host", "dial tcp", "server misbehaving", "connection error", "fetch failed", "enotfound", "eai_again", "econnrefused", "enetunreach", "getaddrinfo", "could not resolve host", "network error")
}
