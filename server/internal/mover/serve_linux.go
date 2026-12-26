package mover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

const (
	maxBatch  = 100
	bodyLimit = 1 << 20 // 100 paths of 4095 bytes in base64 fit
	saveEvery = 10 * time.Minute
	stopLimit = 10 * time.Second
)

// tick is how often a mover that is not ready tries again, and one that is looks
// whether it still is. daily is how often everything is read again. writeLimit is for
// a client that does not take its answer.
var (
	tick       = 30 * time.Second
	daily      = day
	writeLimit = 2 * time.Minute
)

// Run serves until ctx ends. It touches no record and no socket before it has the
// lock, and answers status from then on.
func Run(ctx context.Context, cfg Config, log *slog.Logger) error {
	m, err := open(cfg, log, false)
	if err != nil {
		return err
	}
	defer m.close()
	if cfg.PurgeAsked {
		log.Warn("MMV_MOVER_PURGE is on, but this version cannot purge: books stay in the trash")
	}
	ln, err := listen(cfg.Socket)
	if err != nil {
		return err
	}
	hs := &http.Server{
		Handler:           m.handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: writeLimit, IdleTimeout: 5 * time.Minute,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, peerKey{}, c.(peerConn).uid)
		},
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	served := make(chan error, 1)
	go func() { served <- hs.Serve(&peers{ln, m}) }()
	m.prepare()

	again, save, tidy := time.NewTicker(tick), time.NewTicker(saveEvery), time.NewTicker(daily)
	defer again.Stop()
	defer save.Stop()
	defer tidy.Stop()
	for {
		select {
		case err := <-served:
			return err
		case <-again.C:
			m.watch()
		case <-save.C:
			m.op.Lock()
			m.saveTime()
			m.op.Unlock()
		case <-tidy.C:
			m.tidy()
		case <-ctx.Done():
			// A move that has begun is finished first. The socket stays, and the
			// next mover replaces it.
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopLimit)
			defer cancel()
			err := hs.Shutdown(end)
			m.op.Lock()
			defer m.op.Unlock()
			m.saveTime()
			return err
		}
	}
}

func (m *Mover) watch() {
	if m.ready() != "" {
		m.prepare()
		return
	}
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.confirm(); err != nil {
		m.setNotReady(err.Error())
		return
	}
	m.readHolder()
}

// tidy reads everything again, so that a record that a person has mended counts.
func (m *Mover) tidy() {
	m.op.Lock()
	defer m.op.Unlock()
	if m.ready() != "" || m.confirm() != nil {
		return
	}
	if err := m.load(true); err != nil {
		m.setNotReady(err.Error())
		return
	}
	m.readHolder()
	m.reconcileAll()
	m.pack()
}

// listen makes the socket for the group of its folder, and for nobody else.
func listen(path string) (*net.UnixListener, error) {
	if err := removeSocket(path); err != nil {
		return nil, fmt.Errorf("古いソケットを片付けられません: %w", err)
	}
	old := unix.Umask(0o117)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	unix.Umask(old)
	if err != nil {
		return nil, fmt.Errorf("ソケットを作れません: %w", err)
	}
	ln.SetUnlinkOnClose(false)
	var st, dir unix.Stat_t
	err = errors.Join(unix.Lstat(path, &st), unix.Stat(filepath.Dir(path), &dir))
	if err == nil && (st.Mode&unix.S_IFMT != unix.S_IFSOCK || st.Mode&0o777 != 0o660 || st.Gid != dir.Gid) {
		err = errors.New("ソケットの権限かグループが違います。ソケットのフォルダーは、専用グループの 2750 にします")
	}
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

type peerKey struct{}

type peerConn struct {
	net.Conn
	uid uint32
}

// peers hangs up on everyone but the viewer and the mover's own user. The system
// says who is there, so nobody can pretend.
type peers struct {
	*net.UnixListener
	m *Mover
}

func (p *peers) Accept() (net.Conn, error) {
	for {
		c, err := p.AcceptUnix()
		if err != nil {
			return nil, err
		}
		raw, err := c.SyscallConn()
		var who *unix.Ucred
		if err == nil {
			var inner error
			err = raw.Control(func(h uintptr) {
				who, inner = unix.GetsockoptUcred(int(h), unix.SOL_SOCKET, unix.SO_PEERCRED)
			})
			err = errors.Join(err, inner)
		}
		if err == nil && who != nil && (who.Uid == p.m.cfg.ViewerUID || int(who.Uid) == os.Geteuid()) {
			return peerConn{c, who.Uid}, nil
		}
		_ = c.Close()
	}
}

type status struct {
	Marker     number `json:"marker"`
	Ready      bool   `json:"ready"`
	Reason     string `json:"reason,omitempty"`
	InTrash    int    `json:"inTrash"`
	LastDay    int    `json:"lastDay"`
	Check      int    `json:"check"`
	DayLimit   int    `json:"dayLimit"`
	TotalLimit int    `json:"totalLimit"`
	Elapsed    int64  `json:"elapsed"`
	// Purge is always false: this version cannot.
	Purge bool `json:"purge"`
	// Owner is the state of owner.json, and Since is when its database began to use the
	// trash. Which one it is stays out.
	Owner holding `json:"owner"`
	Since *stamp  `json:"since,omitempty"`
}

func (m *Mover) status() status {
	s := status{Marker: m.cfg.Marker, Reason: m.ready(), DayLimit: m.cfg.DayLimit, TotalLimit: m.cfg.TotalLimit, Elapsed: m.contact.elapsed()}
	s.Ready = s.Reason == ""
	s.InTrash, s.LastDay, s.Check = m.counts()
	m.mu.RLock()
	defer m.mu.RUnlock()
	s.Owner, s.Since = holdUnknown, m.since()
	if m.notReady == "" {
		s.Owner = m.holder.state
	}
	return s
}

// hello is the answer to a greeting. It tells all that status does.
type hello struct {
	status
	standing
}

type answer struct {
	Marker number `json:"marker"`
	Reason string `json:"reason,omitempty"`
	Items  any    `json:"items,omitempty"`
	Item   any    `json:"item,omitempty"`
	Next   number `json:"next,omitempty"`
}

func (m *Mover) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) { reply(w, http.StatusOK, m.status()) })
	command(m, mux, "POST /v1/inspect", func(q struct {
		Items []inspectRequest `json:"items"`
	}) (answer, bool) {
		return answer{Items: each(q.Items, m.inspect)}, len(q.Items) <= maxBatch
	})
	command(m, mux, "POST /v1/lookup", func(q struct {
		Numbers []number `json:"numbers"`
	}) (answer, bool) {
		return answer{Items: each(q.Numbers, m.lookup)}, len(q.Numbers) <= maxBatch
	})
	command(m, mux, "POST /v1/trash", func(q trashRequest) (answer, bool) {
		if q.Number == "" || !q.Owner.valid() {
			return answer{}, false
		}
		return answer{Item: m.putInTrash(q)}, true
	})
	command(m, mux, "POST /v1/owner", func(q struct {
		Owner *ownerID `json:"owner"`
		Seen  string   `json:"seen"`
	}) (answer, bool) {
		if !q.Owner.valid() || q.Seen == "" {
			return answer{}, false
		}
		return answer{Item: m.claim(*q.Owner, q.Seen)}, true
	})
	mux.HandleFunc("POST /v1/hello", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Owner *ownerID `json:"owner"`
			Count *bool    `json:"count"`
		}
		if !read(m, w, r, &q) {
			return
		}
		if !q.Owner.valid() || q.Count == nil {
			m.refuseForm(w)
			return
		}
		s := m.greet(*q.Owner, *q.Count)
		reply(w, http.StatusOK, hello{m.status(), s})
	})
	command(m, mux, "POST /v1/restore", func(q struct {
		Number number `json:"number"`
	}) (answer, bool) {
		if q.Number == "" {
			return answer{}, false
		}
		return answer{Item: m.restore(q.Number)}, true
	})
	mux.HandleFunc("GET /v1/items", func(w http.ResponseWriter, r *http.Request) {
		var after number
		if s := r.URL.Query().Get("after"); s != "" {
			var err error
			if after, err = parseNumber(s); err != nil {
				m.refuseForm(w)
				return
			}
		}
		m.serial(w, func() (answer, bool) { return m.items(after), true })
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if uid, _ := r.Context().Value(peerKey{}).(uint32); uid != m.cfg.ViewerUID {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/status" {
				reply(w, http.StatusForbidden, answer{Marker: m.cfg.Marker, Reason: "forbidden"})
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func each[Q any, R any](qs []Q, do func(Q) R) []R {
	all := make([]R, 0, min(len(qs), maxBatch))
	if len(qs) <= maxBatch {
		for _, q := range qs {
			all = append(all, do(q))
		}
	}
	return all
}

func command[Q any](m *Mover, mux *http.ServeMux, pattern string, do func(Q) (answer, bool)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		var q Q
		if read(m, w, r, &q) {
			m.serial(w, func() (answer, bool) { return do(q) })
		}
	})
}

// read takes all of a request before any lock: a slow one must hold up nobody.
func read(m *Mover, w http.ResponseWriter, r *http.Request, to any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
	if err == nil {
		err = strict(raw, to)
	}
	if err != nil {
		m.refuseForm(w)
	}
	return err == nil
}

func (m *Mover) refuseForm(w http.ResponseWriter) {
	reply(w, http.StatusBadRequest, answer{Marker: m.cfg.Marker, Reason: "bad_request"})
}

// serial answers after it has let go: a client that does not read must hold up nobody.
func (m *Mover) serial(w http.ResponseWriter, do func() (answer, bool)) {
	code, a := m.inTurn(do)
	reply(w, code, a)
}

// inTurn does one thing at a time, and only while the marker is the right one.
func (m *Mover) inTurn(do func() (answer, bool)) (int, answer) {
	m.op.Lock()
	defer m.op.Unlock()
	if m.ready() == "" {
		if err := m.confirm(); err != nil {
			m.setNotReady(err.Error())
		}
	}
	if m.ready() != "" {
		return http.StatusServiceUnavailable, answer{Marker: m.cfg.Marker, Reason: "not_ready"}
	}
	a, ok := do()
	if !ok {
		return http.StatusBadRequest, answer{Marker: m.cfg.Marker, Reason: "bad_request"}
	}
	a.Marker = m.cfg.Marker
	return http.StatusOK, a
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

type inspectRequest struct {
	ID   string `json:"id"`
	Path []byte `json:"path"`
}

type inspected struct {
	ID string `json:"id"`
	*identity
	Reason reason `json:"reason,omitempty"`
}

func (m *Mover) inspect(q inspectRequest) inspected {
	if !validPath(string(q.Path), q.ID) {
		return inspected{ID: q.ID, Reason: reasonPath}
	}
	st, err := statBook(m.library, string(q.Path))
	if err != nil {
		return inspected{ID: q.ID, Reason: reasonOf(err)}
	}
	if why := movable(&st, m.trash); why != "" {
		return inspected{ID: q.ID, Reason: why}
	}
	is := identityOf(&st)
	return inspected{ID: q.ID, identity: &is}
}

type item struct {
	result
	Path  []byte `json:"path"`
	Size  int64  `json:"size"`
	Moved stamp  `json:"moved"`
}

func (m *Mover) items(after number) answer {
	list := []item{}
	var a answer
	for _, e := range m.unfinished() {
		if e.Number <= after {
			continue
		}
		if len(list) == maxBatch {
			a.Next = list[maxBatch-1].Number
			break
		}
		list = append(list, item{m.resultOf(e, ""), e.Path, e.Size, e.Moved})
	}
	a.Items = list
	return a
}

// Healthy asks the mover for its status, as the user of the mover.
func Healthy(socket string) error {
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	res, err := client.Get("http://mover/v1/status")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var s status
	if err := json.NewDecoder(io.LimitReader(res.Body, bodyLimit)).Decode(&s); err != nil {
		return err
	}
	if !s.Ready {
		return errors.New(s.Reason)
	}
	return nil
}
