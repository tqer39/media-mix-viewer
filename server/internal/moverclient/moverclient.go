// Package moverclient talks to the mover, the process that may put books of the
// read-only library in its trash and back. Nothing here can remove a book for good, and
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
	helloPath   = "/v1/hello"
	ownerPath   = "/v1/owner"
	inspectPath = "/v1/inspect"
	trashPath   = "/v1/trash"
	restorePath = "/v1/restore"
	lookupPath  = "/v1/lookup"
	itemsPath   = "/v1/items"

	helloLimit = 5 * time.Second  // it waits for nothing on the other side
	ownerLimit = 30 * time.Second // it waits for its turn there
	moveLimit  = time.Minute      // a disk may have to wake up first
	bodyLimit  = 4 << 20

	// MaxBatch is how many books Inspect and Lookup take at once.
	MaxBatch = 100
)

// ErrNotReady means that the mover cannot use its trash now, such as for a disk that
// is missing or another one.
var ErrNotReady = errors.New("the mover is not ready")

// ErrVersion means that the mover does not know these commands, or not in this form.
var ErrVersion = errors.New("the mover is of another version")

// Status is the state of the trash as a whole.
type Status struct {
	// Marker names the trash itself. Numbers mean nothing in another one.
	Marker     string `json:"marker"`
	Ready      bool   `json:"ready"`
	InTrash    int    `json:"inTrash"`
	LastDay    int    `json:"lastDay"`
	DayLimit   int    `json:"dayLimit"`
	TotalLimit int    `json:"totalLimit"`
}

// Standing is how a database stands to the one that the trash belongs to. The times
// are in seconds and missing if there is nothing to tell.
type Standing struct {
	Status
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
// mover finishes or refuses what it was asked as a whole, and the next question tells.
// Each request has a connection of its own, so that a mover that was started anew is
// found at once.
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

// Book is one of the library. Path is relative and need not be UTF-8.
type Book struct{ ID, Path string }

// Identity is what a book is recognised by after a move.
type Identity struct {
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtimeNs"`
	Inode uint64 `json:"inode"`
}

// Inspected is what the mover sees of a book, or why it could not move it.
type Inspected struct {
	ID string `json:"id"`
	Identity
	Reason string `json:"reason"`
}

// Result is the state of one move: none, moving, trashed, restoring, restored,
// purging or purged. Reason is why that is not what was asked for.
type Result struct {
	Number string `json:"number"`
	ID     string `json:"id"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// Item is a book in the trash.
type Item struct {
	Result
	Path  []byte `json:"path"`
	Size  int64  `json:"size"`
	Moved struct {
		At int64 `json:"at"`
	} `json:"moved"`
}

type bookJSON struct {
	ID   string `json:"id"`
	Path []byte `json:"path"`
}

// Stopping tells that the process ends, so that nothing more can be asked.
func (c *Client) Stopping() bool { return c.until.Err() != nil }

// Each of the following also returns the marker of the trash that answered.

// Inspect looks at no more than MaxBatch books. The answers have the same order.
func (c *Client) Inspect(ctx context.Context, books []Book) (string, []Inspected, error) {
	q := struct {
		Items []bookJSON `json:"items"`
	}{}
	for _, b := range books {
		q.Items = append(q.Items, bookJSON{b.ID, []byte(b.Path)})
	}
	var a struct {
		Marker string      `json:"marker"`
		Items  []Inspected `json:"items"`
	}
	if err := c.post(ctx, moveLimit, inspectPath, q, &a); err != nil {
		return "", nil, err
	}
	fits := a.Marker != "" && len(a.Items) == len(books)
	for i := 0; fits && i < len(books); i++ {
		fits = a.Items[i].ID == books[i].ID
	}
	if !fits {
		return "", nil, ErrVersion
	}
	return a.Marker, a.Items, nil
}

// Trash moves one book, if it is still what Inspect saw. A number that was used before
// moves nothing and tells its state. After an error the book may have moved.
func (c *Client) Trash(ctx context.Context, id owner.ID, number string, b Book, is Identity) (string, Result, error) {
	return c.move(ctx, trashPath, number, struct {
		Number string `json:"number"`
		bookJSON
		Identity
		Owner identity `json:"owner"`
	}{number, bookJSON{b.ID, []byte(b.Path)}, is, identity(id)})
}

// Restore puts one book back. After an error it may be back.
func (c *Client) Restore(ctx context.Context, number string) (string, Result, error) {
	return c.move(ctx, restorePath, number, struct {
		Number string `json:"number"`
	}{number})
}

func (c *Client) move(ctx context.Context, path, number string, q any) (string, Result, error) {
	var a struct {
		Marker string `json:"marker"`
		Item   Result `json:"item"`
	}
	if err := c.post(ctx, moveLimit, path, q, &a); err != nil {
		return "", Result{}, err
	}
	if a.Marker == "" || a.Item.Number != number || a.Item.State == "" {
		return "", Result{}, ErrVersion
	}
	return a.Marker, a.Item, nil
}

// Lookup tells where no more than MaxBatch moves stand. The answers have the same order.
func (c *Client) Lookup(ctx context.Context, numbers []string) (string, []Result, error) {
	var a struct {
		Marker string   `json:"marker"`
		Items  []Result `json:"items"`
	}
	if err := c.post(ctx, moveLimit, lookupPath, struct {
		Numbers []string `json:"numbers"`
	}{numbers}, &a); err != nil {
		return "", nil, err
	}
	fits := a.Marker != "" && len(a.Items) == len(numbers)
	for i := 0; fits && i < len(numbers); i++ {
		fits = a.Items[i].Number == numbers[i] && a.Items[i].State != ""
	}
	if !fits {
		return "", nil, ErrVersion
	}
	return a.Marker, a.Items, nil
}

// Items lists all books in the trash, whoever put them there.
func (c *Client) Items(ctx context.Context) (string, []Item, error) {
	var all []Item
	marker, after := "", ""
	for {
		path := itemsPath
		if after != "" {
			path += "?after=" + after
		}
		var a struct {
			Marker string `json:"marker"`
			Items  []Item `json:"items"`
			Next   string `json:"next"`
		}
		if err := c.ask(ctx, moveLimit, http.MethodGet, path, nil, &a); err != nil {
			return "", nil, err
		}
		if a.Marker == "" || a.Items == nil || marker != "" && a.Marker != marker || a.Next != "" && a.Next <= after {
			return "", nil, ErrVersion
		}
		all, marker = append(all, a.Items...), a.Marker
		if after = a.Next; after == "" {
			return marker, all, nil
		}
	}
}

func (c *Client) post(ctx context.Context, limit time.Duration, path string, body, to any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.ask(ctx, limit, http.MethodPost, path, raw, to)
}

func (c *Client) ask(ctx context.Context, limit time.Duration, method, path string, raw []byte, to any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if err := c.until.Err(); err != nil {
		return err
	}
	defer context.AfterFunc(c.until, cancel)()
	req, err := http.NewRequestWithContext(ctx, method, "http://mover"+path, bytes.NewReader(raw))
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
	case http.StatusServiceUnavailable:
		return ErrNotReady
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
