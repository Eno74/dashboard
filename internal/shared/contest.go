package shared

import "errors"

// ErrNoContestThread is what posting in a contest's Discord thread returns when the contest has no
// open thread: the poster opens one (as an alert does) and posts again.
var ErrNoContestThread = errors.New("no contest thread")

// ErrContestFileTooLarge is what attaching a file in a contest's thread returns when Discord
// refuses its size: the poster links the dashboard instead.
var ErrContestFileTooLarge = errors.New("contest file too large for Discord")

type Command struct {
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	ID        string `json:"id"`
	Action    string `json:"action"`
	Text      string `json:"text,omitempty"`
	Concept   int    `json:"concept,omitempty"`
	Expected  string `json:"expected_request,omitempty"`
	By        string `json:"by"`
}
type CommandResult struct {
	Version   int     `json:"version"`
	RequestID string  `json:"request_id"`
	OK        bool    `json:"ok"`
	Code      string  `json:"code"`
	Message   string  `json:"message"`
	State     *string `json:"state"`
}

type ContestControl struct {
	Action   string `json:"action"`
	Label    string `json:"label"`
	Concept  int    `json:"concept,omitempty"`
	Expected string `json:"expected_request,omitempty"`
}
