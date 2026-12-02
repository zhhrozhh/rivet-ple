package engine

import (
	"context"
	"encoding/json"
)

type StepContext struct{ Evidence, Effort string }
type StepContextFunc func(context.Context, string, string, json.RawMessage) (StepContext, error)
type effortKey struct{}

func ThinkingLevel(ctx context.Context) string { v, _ := ctx.Value(effortKey{}).(string); return v }
