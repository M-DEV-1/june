package agent

import (
	"context"
	"fmt"

	"google.golang.org/genai"

	"june/internal/codejob"
)

var codeJobTool = &genai.FunctionDeclaration{
	Behavior: genai.BehaviorNonBlocking,
	Name:     "code_job",
	Description: "Run coding work in the background with a coding tool in a private clone of a git repository; several can run at once and this returns immediately. " +
		"action start needs goal and dir, status needs id, answer needs id and text (the user's answer to the job's question), stop needs id. " +
		"A job cannot see this conversation, so the goal must say everything. It cannot read other projects, push, send, delete outside its clone or pay. A finished job leaves branch june/<id> in the repository. Do not wait for it or poll it.",
	Parameters: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"action": {Type: genai.TypeString, Enum: []string{"start", "status", "answer", "stop"}},
			"goal":   {Type: genai.TypeString, Description: "What to do and how to know it is done."},
			"dir":    {Type: genai.TypeString, Description: "A directory inside the git repository."},
			"cli":    {Type: genai.TypeString, Enum: codejob.Names(), Description: "The coding tool, only when the user names one."},
			"id":     {Type: genai.TypeString},
			"text":   {Type: genai.TypeString},
		},
		Required: []string{"action"},
	},
}

// codeJob runs the code_job tool.
func (a *Agent) codeJob(ctx context.Context, args map[string]any) string {
	if a.CodeJobs == nil {
		return toolError("this session cannot run code jobs")
	}
	arg := func(name string) string { s, _ := args[name].(string); return s }
	id := arg("id")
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
	case "answer":
		err = a.CodeJobs.Answer(id, arg("text"), "")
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
