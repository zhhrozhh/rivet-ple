// Package dispatch releases compiled graph nodes only after successful verification.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type Node struct {
	ID        string
	DependsOn []string `json:"depends_on"`
	Locks     []string `json:"exclusive_locks"`
}
type Outcome struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}
type Stage func(context.Context, string) error

func Run(ctx context.Context, nodes []Node, limit int, execute, verify Stage) (map[string]Outcome, error) {
	return RunManaged(ctx, nodes, limit, func(ctx context.Context, id, feedback string) (string, error) {
		if err := execute(ctx, id); err != nil {
			return "", fmt.Errorf("execution: %w", err)
		}
		return "", verify(ctx, id)
	})
}

// UpstreamIssue pauses the reporter and revokes the producer's accepted revision.
type UpstreamIssue struct{ Producer, Detail string }

func (e *UpstreamIssue) Error() string { return fmt.Sprintf("upstream %s: %s", e.Producer, e.Detail) }

type Rework struct{ Detail string }

func (r *Rework) Error() string { return r.Detail }

type Attempt func(ctx context.Context, id, feedback string) (string, error)

func RunManaged(ctx context.Context, nodes []Node, limit int, attempt Attempt) (map[string]Outcome, error) {
	return RunWithFeedback(ctx, nodes, limit, func(ctx context.Context, id string, feedback Feedback) (string, error) {
		return attempt(ctx, id, feedback.Detail)
	})
}

// Feedback distinguishes defects assigned to this worker from impact checks
// sent to consumers of a superseded artifact.
type Feedback struct {
	Detail     string
	OwnDefects []string
}

func RunWithFeedback(ctx context.Context, nodes []Node, limit int, attempt func(context.Context, string, Feedback) (string, error)) (map[string]Outcome, error) {
	if limit < 1 || len(nodes) == 0 {
		return nil, fmt.Errorf("expected tasks and positive concurrency")
	}
	states := map[string]Outcome{}
	children := map[string][]string{}
	remaining := map[string]int{}
	for _, n := range nodes {
		if _, ok := states[n.ID]; ok || n.ID == "" {
			return nil, fmt.Errorf("empty or duplicate task ID %q", n.ID)
		}
		states[n.ID] = Outcome{State: "pending"}
	}
	var ready []string
	for _, n := range nodes {
		seen := map[string]bool{}
		for _, p := range n.DependsOn {
			if _, ok := states[p]; !ok || seen[p] {
				return nil, fmt.Errorf("%s: invalid dependency %q", n.ID, p)
			}
			seen[p] = true
			children[p] = append(children[p], n.ID)
		}
		remaining[n.ID] = len(seen)
		if len(seen) == 0 {
			ready = append(ready, n.ID)
		}
	}
	// Validate even disconnected cycles before any worker produces side effects.
	for i := 0; i < len(ready); i++ {
		for _, child := range children[ready[i]] {
			remaining[child]--
			if remaining[child] == 0 {
				ready = append(ready, child)
			}
		}
	}
	if len(ready) != len(nodes) {
		return nil, fmt.Errorf("cyclic dependency graph")
	}
	descendants := map[string]map[string]bool{}
	for i := len(ready) - 1; i >= 0; i-- {
		id := ready[i]
		reach := map[string]bool{}
		for _, child := range children[id] {
			reach[child] = true
			for d := range descendants[child] {
				reach[d] = true
			}
		}
		descendants[id] = reach
	}
	type completion struct {
		node   Node
		detail string
		err    error
	}
	done := make(chan completion, limit)
	active := map[string]bool{}
	locks := map[string]bool{}
	notes := map[string][]string{}
	defects := map[string][]string{}
	for {
		for _, n := range nodes {
			if len(active) == limit || ctx.Err() != nil {
				break
			}
			state := states[n.ID].State
			if active[n.ID] || (state != "pending" && state != "pause") {
				continue
			}
			free := true
			for _, p := range n.DependsOn {
				if states[p].State != "succeeded" {
					free = false
				}
			}
			for _, k := range n.Locks {
				if locks[k] {
					free = false
				}
			}
			// An invalidated consumer may still be writing. Drain it before
			// allowing a producer to revise the inputs under its feet.
			if state == "pause" {
				for id := range active {
					if descendants[n.ID][id] {
						free = false
					}
				}
			}
			if !free {
				continue
			}
			active[n.ID] = true
			for _, k := range n.Locks {
				locks[k] = true
			}
			feedback := Feedback{strings.Join(notes[n.ID], "\n"), defects[n.ID]}
			delete(defects, n.ID)
			delete(notes, n.ID)
			states[n.ID] = Outcome{"running", feedback.Detail}
			go func(n Node, msg Feedback) {
				detail, err := attempt(ctx, n.ID, msg)
				done <- completion{n, detail, err}
			}(n, feedback)
		}
		if len(active) == 0 {
			break
		}
		c := <-done
		id := c.node.ID
		delete(active, id)
		for _, k := range c.node.Locks {
			delete(locks, k)
		}
		var issue *UpstreamIssue
		if errors.As(c.err, &issue) && descendants[issue.Producer][id] && strings.TrimSpace(issue.Detail) != "" {
			msg := fmt.Sprintf("Reported by %s about producer %s: %s", id, issue.Producer, issue.Detail)
			defects[issue.Producer] = append(defects[issue.Producer], msg)
			for affected, prev := range states {
				if affected != issue.Producer && !descendants[issue.Producer][affected] {
					continue
				}
				if prev.State == "pending" {
					continue
				}
				notes[affected] = append(notes[affected], msg)
				states[affected] = Outcome{"pause", strings.Join(notes[affected], "\n")}
			}
			continue
		}
		// Ignore the completion of a consumer that used a superseded revision.
		if states[id].State == "pause" {
			continue
		}
		var repair *Rework
		if errors.As(c.err, &repair) {
			defects[id] = append(defects[id], repair.Detail)
			notes[id] = append(notes[id], repair.Detail)
			states[id] = Outcome{"pause", repair.Detail}
			continue
		}
		states[id] = Outcome{"succeeded", c.detail}
		if c.err != nil {
			states[id] = Outcome{"failed", c.err.Error()}
		}
	}
	if ctx.Err() != nil {
		return states, ctx.Err()
	}
	failures := 0
	for _, id := range ready {
		switch states[id].State {
		case "failed":
			failures++
		case "pending", "pause":
			states[id] = Outcome{"blocked", "upstream task did not pass verification: " + states[id].Detail}
		}
	}
	if failures > 0 {
		return states, fmt.Errorf("%d task(s) failed", failures)
	}
	return states, nil
}
