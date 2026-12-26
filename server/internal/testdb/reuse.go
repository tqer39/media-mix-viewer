package testdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"sync"
)

// sqliteConn is what database/sql uses of a connection of modernc.org/sqlite.
type sqliteConn interface {
	driver.Conn
	driver.ConnPrepareContext
	driver.ConnBeginTx
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// reusing opens connections that keep their queries prepared. SQLite prepares one
// again by itself when the schema has changed since.
type reusing struct{ driver.Driver }

func (d reusing) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &reusingConn{sqliteConn: c.(sqliteConn), idle: map[string]driver.Stmt{}}, nil
}

type reusingConn struct {
	sqliteConn
	idle map[string]driver.Stmt // by the query, those that no open rows use
}

func (c *reusingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if q := strings.TrimSpace(query); !strings.HasPrefix(q, "SELECT") && !strings.HasPrefix(q, "WITH") {
		return c.sqliteConn.QueryContext(ctx, query, args)
	}
	s := c.idle[query]
	delete(c.idle, query)
	if s == nil {
		var err error
		if s, err = c.PrepareContext(ctx, query); err != nil {
			return nil, err
		}
	}
	rows, err := s.(driver.StmtQueryContext).QueryContext(ctx, args)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return &reusedRows{Rows: rows, conn: c, stmt: s, query: query}, nil
}

func (c *reusingConn) Close() error {
	for _, s := range c.idle {
		_ = s.Close()
	}
	clear(c.idle)
	return c.sqliteConn.Close()
}

type reusedRows struct {
	driver.Rows
	conn  *reusingConn
	stmt  driver.Stmt
	query string
}

func (r *reusedRows) Close() error {
	err := r.Rows.Close()
	if s := r.stmt; s != nil {
		r.stmt = nil
		if _, there := r.conn.idle[r.query]; there || err != nil {
			_ = s.Close()
		} else {
			r.conn.idle[r.query] = s
		}
	}
	return err
}

var registerReusing = sync.OnceValue(func() error {
	db, err := sql.Open("sqlite", "")
	if err != nil {
		return err
	}
	sql.Register("sqlite-reusing", reusing{db.Driver()})
	return db.Close()
})
