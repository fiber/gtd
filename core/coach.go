package core

import "strings"

// Hints about how a title is put, for someone learning the method. They
// look at the shape of a title only, never at its language: whether it names
// a finished result or a doable step is not something to guess from word
// lists. They never block anything.
const (
	HintOneWord       = "one_word"        // "Kitchen": neither a result nor a step
	HintSameAsProject = "same_as_project" // an action called like its project: the step is not named yet
	HintLikeAction    = "like_action"     // a project called like one of its actions: the outcome is not named yet
	HintTwoSteps      = "two_steps"       // "call Kim and book the room": two actions
	HintQuestion      = "question"        // "Which provider?": a question, not something to do
)

// InboxDays is how long a capture may sit in the inbox before the weekly
// review mentions it.
const InboxDays = 2

// TitleHints returns the hints for an open action or project, in a fixed order.
func TitleHints(st *State, it *Item) []string {
	if it == nil || (it.Kind != KindAction && it.Kind != KindProject) || resolved(it.State) {
		return nil
	}
	var out []string
	title := strings.TrimSpace(it.Title)
	same := func(x *Item) bool { return x != nil && strings.EqualFold(strings.TrimSpace(x.Title), title) }
	if len(strings.Fields(title)) == 1 {
		out = append(out, HintOneWord)
	}
	switch it.Kind {
	case KindAction:
		if it.Project != "" && same(st.Item(it.Project)) {
			out = append(out, HintSameAsProject)
		}
		low := " " + strings.ToLower(title) + " "
		for _, joint := range []string{" and ", " und ", " & ", " + "} {
			if strings.Contains(low, joint) {
				out = append(out, HintTwoSteps)
				break
			}
		}
	case KindProject:
		like := false
		st.Each(func(x *Item) {
			like = like || x.Kind == KindAction && x.Project == it.ID && !resolved(x.State) && same(x)
		})
		if like {
			out = append(out, HintLikeAction)
		}
	}
	if strings.HasSuffix(title, "?") {
		out = append(out, HintQuestion)
	}
	return out
}

// OldInbox counts the captures that have been in the inbox of a space for
// more than InboxDays.
func OldInbox(st *State, today string) int {
	n := 0
	st.Each(func(it *Item) {
		if it.Kind == KindCapture && it.State == StInbox && daysBetween(it.Created, today) > InboxDays {
			n++
		}
	})
	return n
}
