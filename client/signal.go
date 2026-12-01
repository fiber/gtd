package client

import (
	"context"
	"net/url"
)

// Signals and flags are for a watcher: a program that knows when something
// outside is over (a build, a review, a delivery) or how much of something
// is pending. They need a token of the type "Only report signals", which can
// do nothing else.

// Signal is something the user's actions wait for: "source:name".
type Signal struct {
	Key     string `json:"key"`
	Waiting int    `json:"waiting"` // how many actions wait for it
}

// Signals lists what the user's actions wait for from the given source, so
// that a watcher looks only at what somebody waits for.
func (c *Client) Signals(ctx context.Context, source string) ([]Signal, error) {
	var out struct {
		Signals []Signal `json:"signals"`
	}
	err := c.do(ctx, "GET", "/api/v1/signals?source="+url.QueryEscape(source), nil, &out)
	return out.Signals, err
}

// SignalOver reports that what a signal stands for is over: the actions
// that wait for it become next again, and it returns how many. said is one
// word for how it ended ("merged", "delivered"); link, if not empty, is an
// http(s) address where to read about it.
func (c *Client) SignalOver(ctx context.Context, key, said, link string) (int, error) {
	in := map[string]string{"key": key, "said": said}
	if link != "" {
		in["url"] = link
	}
	var out struct {
		Moved int `json:"moved"`
	}
	err := c.do(ctx, "POST", "/api/v1/signals", in, &out)
	return out.Moved, err
}

// Flag is a number the user sees on their Engage page without it filling
// their inbox: "3 reviews wait for you". Count 0 takes it down.
type Flag struct {
	Key   string `json:"key"` // "source:name", the same on every call
	Count int    `json:"count"`
	Text  string `json:"text"` // what the number counts
	URL   string `json:"url"`  // where to look at it; may be empty
}

// SetFlag sets or takes down one flag.
func (c *Client) SetFlag(ctx context.Context, f Flag) error {
	return c.do(ctx, "POST", "/api/v1/signals/flags", f, nil)
}
