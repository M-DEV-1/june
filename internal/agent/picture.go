package agent

import (
	"context"

	"google.golang.org/genai"
)

// pictureParts is the picture a voice tool call just took, to go with its result. Input: the call's context and the tool's name. Output: the picture, or nil for any other tool and for a look that took none.
func pictureParts(ctx context.Context, tool string) []*genai.FunctionResponsePart {
	if tool != "look" {
		return nil
	}
	shot, ok := takeLook(ctx)
	if !ok {
		return nil
	}
	return []*genai.FunctionResponsePart{{InlineData: &genai.FunctionResponseBlob{Data: shot.Data, MIMEType: shot.Mime}}}
}
