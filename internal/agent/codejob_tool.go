package agent

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/genai"
)

// redactLine reports whether line names a secret, by the field words of secretPattern or the credential paths of isSensitivePath. A bare token with neither passes.
func redactLine(line string) bool {
	return secretPattern.MatchString(line) || isSensitivePath(line)
}

// RedactBlock drops every line of s that redactLine matches.
func RedactBlock(s string) string {
	lines := strings.Split(s, "\n")
	kept := lines[:0]
	for _, l := range lines {
		if !redactLine(l) {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

var codeJobTool = &genai.FunctionDeclaration{
	Behavior: genai.BehaviorNonBlocking,
	Name:     "code_job",
	Description: "Run coding work in the background with Claude Code or Codex in a private clone of a git repository; several can run at once and this returns immediately. " +
		"action start needs goal and dir, status needs id, answer needs id and text (the user's answer to the job's question), stop needs id. " +
		"A job cannot see this conversation, so the goal must say everything. It cannot read other projects, push, send, delete outside its clone or pay. A finished job leaves branch june/<id> in the repository. Do not wait for it or poll it.",
	Parameters: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"action": {Type: genai.TypeString, Enum: []string{"start", "status", "answer", "stop"}},
			"goal":   {Type: genai.TypeString, Description: "What to do and how to know it is done."},
			"dir":    {Type: genai.TypeString, Description: "A directory inside the git repository."},
			"cli":    {Type: genai.TypeString, Enum: []string{"claude", "codex"}},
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
		j, err := a.CodeJobs.Start(ctx, RedactBlock(arg("goal")), arg("dir"), arg("cli"))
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
		err = a.CodeJobs.Answer(id, RedactBlock(arg("text")))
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
