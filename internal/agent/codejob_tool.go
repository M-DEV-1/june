package agent

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"june/internal/hide"
	"june/internal/util"

	"google.golang.org/genai"

	"june/internal/codejob"
)

var codeJobTool = &genai.FunctionDeclaration{
	Behavior: genai.BehaviorNonBlocking,
	Name:     "code_job",
	Description: "Run coding work in the background with a coding tool in a private clone of a git repository; several can run at once and this returns immediately. " +
		"action start needs goal and dir, status needs id, about needs item (a work item's id, or none for the one the box showed) and returns that session's last turns with its question, branch and pull request, pr needs number (and item) and returns that pull request as GitHub has it, both read only, review needs link, the address of a GitHub pull request from their words or read off their screen, and is for when they ask for a review, answer needs id, text (the user's answer) and question (as the box or the waiting list gave it) and is only for words that clearly answer that question, otherwise ask them, later needs nothing and puts off the item the box showed, as its Not now button does, stop needs id. " +
		"A job cannot see this conversation, so the goal must say everything. It cannot read other projects, push, send, delete outside its clone or pay. A finished job leaves branch june/<id> in the repository. Do not wait for it or poll it.",
	Parameters: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"action":   {Type: genai.TypeString, Enum: []string{"start", "status", "about", "pr", "review", "answer", "later", "stop"}},
			"goal":     {Type: genai.TypeString, Description: "What to do and how to know it is done."},
			"dir":      {Type: genai.TypeString, Description: "The git repository: an absolute path, one from their home folder, or a project's plain name. When the error names several, ask which."},
			"cli":      {Type: genai.TypeString, Enum: codejob.Names(), Description: "The coding tool, only when the user names one."},
			"id":       {Type: genai.TypeString},
			"text":     {Type: genai.TypeString},
			"item":     {Type: genai.TypeString},
			"number":   {Type: genai.TypeString},
			"link":     {Type: genai.TypeString},
			"new":      {Type: genai.TypeBoolean, Description: "With start: start although a job of this project waits for an answer."},
			"question": {Type: genai.TypeString},
		},
		Required: []string{"action"},
	},
}

// Waiting is one item that needs the owner: its work-list id, the directory of its project and the question as it stands.
type Waiting struct{ ID, Dir, Question string }

// waitingMost is how many waiting jobs an ask is told about, about 40 tokens each.
const waitingMost = 3

// WaitingHead starts the quoted block that tells the model what waits for the owner's answer.
const WaitingHead = "What waits for their answer, the first in front:"

// WaitingBlock renders what waits for the owner as quoted material to put ahead of a typed question, one job a line with its id, project and question, or "" when nothing waits. Secret values are taken out and the rest stays.
func (a *Agent) WaitingBlock(ctx context.Context) string {
	if a.Waits == nil {
		return ""
	}
	var b strings.Builder
	// Only a job can be answered from here, so nothing else is told.
	jobs := slices.DeleteFunc(a.Waits(ctx), func(w Waiting) bool { return !strings.HasPrefix(w.ID, "job:") })
	for _, w := range jobs[:min(len(jobs), waitingMost)] {
		fmt.Fprintf(&b, "%s · %s · %s\n", w.ID, filepath.Base(w.Dir), util.OneLine(w.Question))
	}
	lines := strings.TrimSpace(hide.Secrets(b.String()))
	if lines == "" {
		return ""
	}
	return WaitingHead + "\n" + util.Quote(lines) + "\n"
}

// prNumber is a pull request's number, the only thing of the model's that reaches the gh command line.
var prNumber = regexp.MustCompile(`^[0-9]{1,9}$`)

// prBytes is how much of a pull request June is given, about 1,500 tokens.
const prBytes = 6000

// viewPR reads one pull request with gh in a project's directory, within ten seconds. Input: the directory and the number. Output: gh's JSON of its title, body, state, size, files and checks. A variable so a test can stand in for gh.
var viewPR = func(ctx context.Context, dir, number string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", number, "--json", "title,body,url,state,isDraft,additions,deletions,changedFiles,files,statusCheckRollup")
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

// codeJob runs the code_job tool.
func (a *Agent) codeJob(ctx context.Context, args map[string]any) string {
	arg := func(name string) string { s, _ := args[name].(string); return s }
	id := arg("id")
	if arg("action") == "about" {
		// The end of a session is read only in a turn the owner started, for the item the box showed or for one that waits on the work list, which SessionEnd checks.
		shown, owner := ctx.Value(shownItemKey{}).([2]string)
		item := cmp.Or(arg("item"), shown[0])
		if !owner || a.SessionEnd == nil || item == "" {
			return toolError("nothing more is known about that item")
		}
		end := strings.TrimSpace(hide.Secrets(a.SessionEnd(item)))
		if end == "" {
			return toolError("nothing more is known about that item")
		}
		return util.Quote(end)
	}
	// A pull request is looked at, never changed, and only in a turn the owner started, in the project of the item they are talking about or one that waits.
	if arg("action") == "pr" {
		shown, owner := ctx.Value(shownItemKey{}).([2]string)
		item := cmp.Or(arg("item"), shown[0])
		if !owner || a.Waits == nil || !prNumber.MatchString(arg("number")) {
			return toolError("a pull request is read by its number, when they have just asked about it")
		}
		for _, w := range a.Waits(ctx) {
			if w.ID != item || w.Dir == "" {
				continue
			}
			out, err := viewPR(ctx, w.Dir, arg("number"))
			if err != nil {
				return toolError("the pull request could not be read: " + err.Error())
			}
			return util.Quote(util.UTF8Bytes(hide.Secrets(out), prBytes))
		}
		return toolError("that item is not one that waits for them, so its project is not known")
	}
	// A review reads and posts nothing, and starts only in a turn the owner started.
	if arg("action") == "review" {
		if _, owner := ctx.Value(shownItemKey{}).([2]string); !owner || a.Review == nil {
			return toolError("this session cannot review pull requests")
		}
		if err := a.Review(arg("link")); err != nil {
			return toolError(err.Error())
		}
		return "The review has started. A card shows the verdict when it is done, or why there is none. Nothing is posted or approved without their press. Do not wait for it."
	}
	// An item is put off only in a turn the owner started, and only the one the box showed them.
	if arg("action") == "later" {
		shown, owner := ctx.Value(shownItemKey{}).([2]string)
		if !owner || shown[0] == "" || a.PutOff == nil {
			return toolError("an item is put off only when they have just asked for it about the one the box shows")
		}
		if err := a.PutOff(ctx, shown[0]); err != nil {
			return toolError(err.Error())
		}
		return "Put off " + shown[0] + ". It comes back when it moves again."
	}
	// An answer goes out only in a turn the owner started, to the question they were shown: the box's own item and question when there is one, and otherwise the question the model names. A changed question is refused by the job.
	if arg("action") == "answer" {
		shown, owner := ctx.Value(shownItemKey{}).([2]string)
		if !owner {
			return toolError("a job is answered only when they have just asked for it")
		}
		// With nothing in the box, or later in a conversation, the question may be one the model names from the waiting list. Words typed straight under another item are never sent to this job unasked.
		if other := strings.TrimPrefix(shown[0], "job:") != id; other && shown[0] != "" && ctx.Value(underItemKey{}) != nil {
			return toolError("nothing was sent, because the box showed them another question. Name this job's question and what you would send, and ask whether to send it; when they say yes, call answer again")
		} else if other {
			shown = [2]string{id, arg("question")}
		}
		if shown[1] == "" {
			return toolError("an answer needs the job's question as they were shown it")
		}
		answer := a.AnswerJob
		if answer == nil && a.CodeJobs != nil {
			answer = a.CodeJobs.Answer
		}
		if answer == nil {
			return toolError("this session cannot answer jobs")
		}
		if err := answer(id, arg("text"), shown[1]); err != nil {
			return toolError(err.Error())
		}
		return fmt.Sprintf("Sent %q as the answer to %q (job %s).", arg("text"), shown[1], id)
	}
	// A job of the same project that waits for an answer is named first, so a new one is started on purpose and not in place of an answer.
	if fresh, _ := args["new"].(bool); arg("action") == "start" && !fresh && a.Waits != nil {
		dir := arg("dir")
		if a.CodeJobs != nil {
			// A dir that means no one repository is left for Start to report.
			if found, err := a.CodeJobs.Dir(ctx, dir); err == nil {
				dir = found
			}
		}
		for _, w := range a.Waits(ctx) {
			if in, err := filepath.Rel(w.Dir, dir); err == nil && strings.HasPrefix(w.ID, "job:") && w.Dir != "" && filepath.IsLocal(in) {
				return fmt.Sprintf("Nothing was started. Job %s in this project waits for an answer to %q. If their words answer that, use action answer with that id and question; to start another job all the same, call start again with new set to true.", strings.TrimPrefix(w.ID, "job:"), w.Question)
			}
		}
	}
	if a.CodeJobs == nil {
		return toolError("this session cannot run code jobs")
	}
	var err error
	switch arg("action") {
	case "start":
		j, err := a.CodeJobs.Start(ctx, arg("goal"), arg("dir"), arg("cli"))
		if err != nil {
			return toolError(err.Error())
		}
		return fmt.Sprintf("Code job %s is %s. %s", j.ID, j.State, j.Last)
	case "status":
		j, err := a.CodeJobs.Get(ctx, id)
		if err != nil {
			return toolError("no such code job: " + err.Error())
		}
		return fmt.Sprintf("Code job %s is %s on branch %s, %d commits. Goal: %s. Question: %s. Result: %s. Error: %s. Latest: %s", j.ID, j.State, j.Branch, j.Commits, j.Goal, j.Question, j.Say, j.Err, j.Last)
	case "stop":
		err = a.CodeJobs.Stop(id)
	default:
		return toolError("action must be start, status, answer or stop")
	}
	if err != nil {
		return toolError(err.Error())
	}
	return "Done: " + arg("action") + " " + id
}
