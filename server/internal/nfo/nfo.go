// Package nfo reads the few fields the viewer shows from the information file
// (movie.nfo) that media managers write next to a video. It never follows a
// reference to anything outside the bytes it is given.
package nfo

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/videomatch"
)

const (
	// Max is the largest file that is read.
	Max = 1 << 20
	// Longer text is cut, except for identifiers: a cut one could match by accident.
	textMax   = 200
	idMax     = 300
	actorsMax = 10
	tagsMax   = 2 // more say the same as two: undecided
)

var (
	ErrEmpty    = errors.New("the information file is empty")
	ErrTooLarge = errors.New("the information file is too large")
	ErrEncoding = errors.New("the information file is not UTF-8")
	ErrDTD      = errors.New("the information file declares a document type")
	ErrBroken   = errors.New("the information file is not well-formed")
)

// Info is what one file says. Other elements are not kept in any way.
type Info struct {
	Title     string
	Studio    string
	Premiered string // 2006-01-02
	Actors    []string
	Tags      []videomatch.Tag // every metatubeid, at most two
}

const mark = "\uFEFF"

// Parse reads a whole file.
func Parse(data []byte) (Info, error) {
	switch {
	case len(data) > Max:
		return Info{}, ErrTooLarge
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) || !utf8.Valid(data):
		return Info{}, ErrEncoding
	}
	// encoding/xml hands the byte order mark on as text. Only one is a mark: what
	// is behind it is content, and content before the first element is an error.
	data = bytes.TrimPrefix(data, []byte(mark))
	if len(bytes.TrimSpace(data)) == 0 {
		return Info{}, ErrEmpty
	}
	in := xml.NewDecoder(bytes.NewReader(data))
	in.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		if l := strings.ToLower(label); l == "utf8" || l == "us-ascii" {
			return r, nil
		}
		return nil, ErrEncoding
	}
	var p parser
	for {
		token, err := in.Token()
		if errors.Is(err, io.EOF) {
			if !p.done {
				return Info{}, ErrBroken
			}
			return p.info, nil
		}
		if errors.Is(err, ErrEncoding) {
			return Info{}, ErrEncoding
		}
		if err != nil {
			return Info{}, ErrBroken
		}
		if err := p.take(token); err != nil {
			return Info{}, err
		}
	}
}

type parser struct {
	info  Info
	depth int
	done  bool
	field string // the element right below the outermost one
	text  strings.Builder
	child bool // that has elements of its own
	// name is set inside the name of an actor, the one text read from further down.
	name  bool
	actor strings.Builder
}

func (p *parser) take(token xml.Token) error {
	switch t := token.(type) {
	case xml.Directive:
		return ErrDTD
	case xml.StartElement:
		if p.done {
			return ErrBroken // a second outermost element
		}
		p.depth++
		name := ""
		if t.Name.Space == "" {
			name = strings.ToLower(t.Name.Local)
		}
		switch {
		case p.depth == 2:
			p.field, p.child = name, false
			p.text.Reset()
		case p.depth > 2:
			p.child = true
			// Other elements inside the name leave it unread.
			p.name = p.depth == 3 && p.field == "actor" && name == "name"
			p.actor.Reset()
		}
	case xml.CharData:
		switch {
		case p.depth == 0:
			if len(bytes.TrimSpace(t)) > 0 {
				return ErrBroken
			}
		case p.depth == 2:
			p.text.Write(t)
		case p.name:
			p.actor.Write(t)
		}
	case xml.EndElement:
		switch p.depth {
		case 3:
			if name := show(p.actor.String()); p.name && name != "" && len(p.info.Actors) < actorsMax && !slices.Contains(p.info.Actors, name) {
				p.info.Actors = append(p.info.Actors, name)
			}
			p.name = false
		case 2:
			p.keep()
		case 1:
			p.done = true
		}
		p.depth--
	}
	return nil
}

var date = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func (p *parser) keep() {
	text := p.text.String()
	if p.field == "metatubeid" {
		tag := videomatch.Tag{Odd: p.child || utf8.RuneCountInString(text) > idMax}
		if !tag.Odd {
			tag.Text = strings.TrimSpace(text)
		}
		if len(p.info.Tags) < tagsMax {
			p.info.Tags = append(p.info.Tags, tag)
		}
		return
	}
	if p.child {
		return
	}
	first := func(to *string, value string) {
		if *to == "" {
			*to = value
		}
	}
	switch p.field {
	case "title":
		first(&p.info.Title, show(text))
	case "studio":
		first(&p.info.Studio, show(text))
	case "premiered":
		if day := strings.TrimSpace(text); date.MatchString(day) {
			if _, err := time.Parse(time.DateOnly, day); err == nil {
				first(&p.info.Premiered, day)
			}
		}
	}
}

// show makes a text fit for a list.
func show(s string) string {
	s = metadata.Clean(s)
	if utf8.RuneCountInString(s) > textMax {
		s = strings.TrimSpace(string([]rune(s)[:textMax]))
	}
	return s
}
