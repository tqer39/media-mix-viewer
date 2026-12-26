package mover

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

type state string

const (
	stateNone      state = "none" // no record; only in answers
	stateMoving    state = "moving"
	stateTrashed   state = "trashed"
	stateRestoring state = "restoring"
	stateRestored  state = "restored"
	// A later version writes these two. This one only has to understand them.
	statePurging state = "purging"
	statePurged  state = "purged"
)

func (s state) final() bool { return s == stateRestored || s == statePurged }

func (s state) known() bool {
	switch s {
	case stateMoving, stateTrashed, stateRestoring, stateRestored, statePurging, statePurged:
		return true
	}
	return false
}

// identity is how a book is recognised after a rename.
type identity struct {
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtimeNs"`
	Inode uint64 `json:"inode"`
}

// stamp is a moment by both clocks: the server's, in Unix seconds, and the seconds
// that the viewer has been in touch with the mover, which never go back.
type stamp struct {
	At      int64 `json:"at"`
	Elapsed int64 `json:"elapsed"`
}

// within tells whether less than d has passed by at least one clock. A clock that
// was put forward therefore ends nothing early.
func (s stamp) within(d time.Duration, now stamp) bool {
	limit := int64(d / time.Second)
	return now.At-s.At < limit || now.Elapsed-s.Elapsed < limit
}

const recordVersion = 1

// summary is what stays of a move for good. It has no path.
type summary struct {
	Version int    `json:"v"`
	Number  number `json:"number"`
	ID      string `json:"id"`
	State   state  `json:"state"`
	Moved   stamp  `json:"moved"`
	Ended   *stamp `json:"ended,omitempty"`
}

type record struct {
	summary
	Path []byte `json:"path"` // base64 in the file: names are bytes
	identity
}

func (r summary) check() error {
	if r.Version != recordVersion || r.Number == "" || r.ID == "" || !r.State.known() || r.State.final() != (r.Ended != nil) {
		return errors.New("not a record of this version")
	}
	return nil
}

func decodeRecord(raw []byte, n number) (record, error) {
	var r record
	if err := strict(raw, &r); err != nil {
		return r, err
	}
	if r.Number != n || !validPath(string(r.Path), r.ID) || r.Inode == 0 {
		return r, errors.New("the record does not fit its name or path")
	}
	return r, r.check()
}

func decodeFinished(raw []byte) ([]summary, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != '\n' {
		return nil, errors.New("the last line is cut short")
	}
	var all []summary
	for i, line := range bytes.Split(raw[:len(raw)-1], []byte("\n")) {
		var s summary
		err := strict(line, &s)
		if err == nil {
			err = s.check()
		}
		if err == nil && !s.State.final() {
			err = errors.New("not finished")
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		all = append(all, s)
	}
	return all, nil
}

func encode(v any) []byte {
	raw, _ := json.Marshal(v) // only strings, numbers and bytes
	return append(raw, '\n')
}

// strict refuses fields it does not know: a later version meant something by them.
func strict(raw []byte, to any) error { return strictFrom(bytes.NewReader(raw), to) }

func strictFrom(in io.Reader, to any) error {
	d := json.NewDecoder(in)
	d.DisallowUnknownFields()
	if err := d.Decode(to); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more than one value")
	}
	return nil
}
