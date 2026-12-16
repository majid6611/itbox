// Package fakedav is a tiny in-memory WebDAV server for tests: just the
// methods the file browser uses (PROPFIND, GET, PUT, MKCOL, MOVE, DELETE),
// with the same status codes the real hacdias/webdav server answers.
// Test-only; nothing in the product imports it.
package fakedav

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type node struct {
	dir  bool
	data []byte
	mod  time.Time
}

// Server holds the files; paths are decoded and start with "/" ("/alice/a.txt").
type Server struct {
	*httptest.Server
	mu    sync.Mutex
	nodes map[string]*node
	Calls []string // "METHOD /decoded/path", in order, for asserting what was (not) touched
}

func New() *Server {
	s := &Server{nodes: map[string]*node{"/": {dir: true}}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Put creates a file, and any missing parent folders.
func (s *Server) Put(p string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mkparents(p)
	s.nodes[p] = &node{data: data, mod: time.Now()}
}

// PutAt is Put with a chosen modified time.
func (s *Server) PutAt(p string, data []byte, mod time.Time) {
	s.Put(p, data)
	s.mu.Lock()
	s.nodes[p].mod = mod
	s.mu.Unlock()
}

// Dir creates a folder, and any missing parents.
func (s *Server) Dir(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mkparents(p + "/x")
	s.nodes[p] = &node{dir: true, mod: time.Now()}
}

func (s *Server) Get(p string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.nodes[p]
	if !ok || n.dir {
		return nil, false
	}
	return n.data, true
}

func (s *Server) Has(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.nodes[p]
	return ok
}

// Paths lists every path except the root, sorted.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for p := range s.nodes {
		if p != "/" {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) mkparents(p string) {
	for i := 1; i < len(p); i++ {
		if p[i] == '/' {
			if _, ok := s.nodes[p[:i]]; !ok {
				s.nodes[p[:i]] = &node{dir: true, mod: time.Now()}
			}
		}
	}
}

func parent(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "/"
	}
	return p[:i]
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := strings.TrimSuffix(r.URL.Path, "/") // r.URL.Path is already decoded
	if p == "" {
		p = "/"
	}
	s.Calls = append(s.Calls, r.Method+" "+p)
	n, exists := s.nodes[p]
	switch r.Method {
	case "PROPFIND":
		if !exists {
			http.NotFound(w, r)
			return
		}
		list := []string{p}
		if n.dir && r.Header.Get("Depth") != "0" {
			var kids []string
			for q := range s.nodes {
				if q != "/" && q != p && parent(q) == p {
					kids = append(kids, q)
				}
			}
			sort.Strings(kids)
			list = append(list, kids...)
		}
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
		for _, q := range list {
			c := s.nodes[q]
			href := (&url.URL{Path: q}).EscapedPath()
			if c.dir && q != "/" {
				href += "/"
			}
			var esc bytes.Buffer
			xml.EscapeText(&esc, []byte(href))
			fmt.Fprintf(&b, `<D:response><D:href>%s</D:href><D:propstat><D:prop>`, esc.String())
			if c.dir {
				b.WriteString(`<D:resourcetype><D:collection/></D:resourcetype>`)
			} else {
				fmt.Fprintf(&b, `<D:resourcetype/><D:getcontentlength>%d</D:getcontentlength>`, len(c.data))
			}
			fmt.Fprintf(&b, `<D:getlastmodified>%s</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, c.mod.UTC().Format(http.TimeFormat))
		}
		b.WriteString(`</D:multistatus>`)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		io.WriteString(w, b.String())
	case "GET":
		if !exists || n.dir {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(n.data)))
		w.Write(n.data)
	case "PUT":
		if pp, ok := s.nodes[parent(p)]; !ok || !pp.dir {
			http.Error(w, "no parent", http.StatusConflict)
			return
		}
		data, _ := io.ReadAll(r.Body)
		s.nodes[p] = &node{data: data, mod: time.Now()}
		if exists {
			w.WriteHeader(http.StatusNoContent)
		} else {
			w.WriteHeader(http.StatusCreated)
		}
	case "MKCOL":
		if exists {
			http.Error(w, "exists", http.StatusMethodNotAllowed)
			return
		}
		if pp, ok := s.nodes[parent(p)]; !ok || !pp.dir {
			http.Error(w, "no parent", http.StatusConflict)
			return
		}
		s.nodes[p] = &node{dir: true, mod: time.Now()}
		w.WriteHeader(http.StatusCreated)
	case "DELETE":
		if !exists {
			http.NotFound(w, r)
			return
		}
		for q := range s.nodes {
			if q == p || strings.HasPrefix(q, p+"/") {
				delete(s.nodes, q)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case "MOVE":
		if !exists {
			http.NotFound(w, r)
			return
		}
		du, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || du.Path == "" {
			http.Error(w, "bad destination", http.StatusBadRequest)
			return
		}
		d := strings.TrimSuffix(du.Path, "/")
		if pp, ok := s.nodes[parent(d)]; !ok || !pp.dir {
			http.Error(w, "no parent", http.StatusConflict)
			return
		}
		if _, ok := s.nodes[d]; ok {
			if r.Header.Get("Overwrite") == "F" {
				http.Error(w, "exists", http.StatusPreconditionFailed)
				return
			}
			for q := range s.nodes {
				if q == d || strings.HasPrefix(q, d+"/") {
					delete(s.nodes, q)
				}
			}
		}
		moved := map[string]*node{}
		for q, c := range s.nodes {
			if q == p || strings.HasPrefix(q, p+"/") {
				moved[d+strings.TrimPrefix(q, p)] = c
				delete(s.nodes, q)
			}
		}
		for q, c := range moved {
			s.nodes[q] = c
		}
		w.WriteHeader(http.StatusCreated)
	default:
		http.Error(w, "unsupported", http.StatusMethodNotAllowed)
	}
}
