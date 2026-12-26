package agent

import (
	"context"
	"fmt"
	"strings"

	"june/internal/util"

	"google.golang.org/genai"

	"june/internal/codejob"
)

var codeJobTool = &genai.FunctionDeclaration{
	Behavior: genai.BehaviorNonBlocking,
	Name:     "code_job",
	Description: "Run coding work in the background with a coding tool in a private clone of a git repository; several can run at once and this returns immediately. " +
		"action start needs goal and dir, status needs id, about needs item (a work item's id, such as the one the box showed) and returns how that session ended, for when they ask what it is about, answer needs id and text (the user's answer), and question (the job's question as its status gave it) when no box showed it, later needs nothing and puts off the item the box showed, as its Not now button does, stop needs id. " +
		"A job cannot see this conversation, so the goal must say everything. It cannot read other projects, push, send, delete outside its clone or pay. A finished job leaves branch june/<id> in the repository. Do not wait for it or poll it.",
	Parameters: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"action":   {Type: genai.TypeString, Enum: []string{"start", "status", "about", "answer", "later", "stop"}},
			"goal":     {Type: genai.TypeString, Description: "What to do and how to know it is done."},
			"dir":      {Type: genai.TypeString, Description: "A directory inside the git repository."},
			"cli":      {Type: genai.TypeString, Enum: codejob.Names(), Description: "The coding tool, only when the user names one."},
			"id":       {Type: genai.TypeString},
			"text":     {Type: genai.TypeString},
			"item":     {Type: genai.TypeString},
			"question": {Type: genai.TypeString},
		},
		Required: []string{"action"},
	},
}

// codeJob runs the code_job tool.
func (a *Agent) codeJob(ctx context.Context, args map[string]any) string {
	arg := func(name string) string { s, _ := args[name].(string); return s }
	id := arg("id")
	if arg("action") == "about" {
		// The end of a session is read for the item the box showed, or for one that waits on the work list, which SessionEnd checks.
		item := arg("item")
		if shown, _ := ctx.Value(shownItemKey{}).([2]string); item == "" {
			item = shown[0]
		}
		if a.SessionEnd == nil || item == "" {
			return toolError("nothing more is known about that item")
		}
		end := strings.TrimSpace(RedactBlock(a.SessionEnd(item)))
		if end == "" {
			return toolError("nothing more is known about that item")
		}
		return util.Quote(end)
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
		if shown[0] == "" {
			shown = [2]string{id, arg("question")}
		}
		if shown[1] == "" || strings.TrimPrefix(shown[0], "job:") != id {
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
