// Package moverclient talks to the mover, the process that may put books of the
// read-only library in its trash. This side can only say which database it runs on and
// ask to become the one that the trash belongs to: nothing here can move a book, and
// TestNothingElseIsSent keeps it so.
package moverclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

const (
	helloPath = "/v1/hello"
	ownerPath = "/v1/owner"

	helloLimit = 5 * time.Second  // it waits for nothing on the other side
	ownerLimit = 30 * time.Second // it waits for its turn there
	bodyLimit  = 1 << 20
)

// ErrVersion means that the mover does not know these commands, or not in this form.
var ErrVersion = errors.New("the mover is of another version")

// Standing is how a database stands to the one that the trash belongs to. The times
// are in seconds and missing if there is nothing to tell.
type Standing struct {
	Relation    string `json:"relation"`
	LastContact *int64 `json:"lastContact"`
	Wait        *int64 `json:"wait"`
	Seen        string `json:"seen"`
	Since       *struct {
		At int64 `json:"at"`
	} `json:"since"`
	// Reason is why Claim changed nothing, or empty.
	Reason string `json:"reason"`
}

// Client is for one socket.
type Client struct {
	until context.Context //nolint:containedctx // the life of the process, not of a request
	http  http.Client
}

// New does not connect yet. When until ends, nobody waits for an answer any more: the
// mover finishes or refuses what it was asked as a whole, and the next Hello tells. Each request has a connection of its own, so that a mover
// that was started anew is found at once.
func New(until context.Context, socket string) *Client {
	return &Client{until, http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}}
}

type identity struct {
	File string `json:"file"`
	Born string `json:"born"`
}

// Hello says that a viewer is at work on this database. With count the time until now
// may count as time in which it could reach the mover.
func (c *Client) Hello(ctx context.Context, id owner.ID, count bool) (Standing, error) {
	var s Standing
	err := c.post(ctx, helloLimit, helloPath, struct {
		Owner identity `json:"owner"`
		Count bool     `json:"count"`
	}{identity(id), count}, &s)
	// The reason here is about the mover as a whole.
	s.Reason = ""
	return s, err
}

// Claim asks for the trash. seen is what Hello told about the one that has it now.
func (c *Client) Claim(ctx context.Context, id owner.ID, seen string) (Standing, error) {
	var a struct {
		Item *Standing `json:"item"`
	}
	err := c.post(ctx, ownerLimit, ownerPath, struct {
		Owner identity `json:"owner"`
		Seen  string   `json:"seen"`
	}{identity(id), seen}, &a)
	if err != nil {
		return Standing{}, err
	}
	if a.Item == nil {
		return Standing{}, ErrVersion
	}
	return *a.Item, nil
}

func (c *Client) post(ctx context.Context, limit time.Duration, path string, body, to any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := c.until.Err(); err != nil {
		return err
	}
	defer context.AfterFunc(c.until, cancel)()
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://mover"+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest:
		return ErrVersion
	default:
		return fmt.Errorf("the mover answered %d", res.StatusCode)
	}
	if raw, err = io.ReadAll(io.LimitReader(res.Body, bodyLimit)); err != nil {
		return err
	}
	if json.Unmarshal(raw, to) != nil {
		return ErrVersion
	}
	return nil
}
