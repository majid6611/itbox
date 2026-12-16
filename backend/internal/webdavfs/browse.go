package webdavfs

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Raw WebDAV calls for the web file browser. Every path here is a clean,
// slash-prefixed path that already went through Resolve ("/alice/docs");
// each segment is percent-encoded on the way out, so names with spaces, #, ?,
// % or & reach the server as the same name.

var (
	ErrExists  = errors.New("already exists")
	ErrMissing = errors.New("not found")
)

// Entry is one file or folder in a listing.
type Entry struct {
	Name     string
	Dir      bool
	Size     int64
	Modified time.Time
}

func (c *Client) target(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return c.baseURL + "/" + strings.Join(segs, "/")
}

// do sends one request. Requests without a body are retried on connection
// errors (the module restarts when accounts change); a streamed body can't be
// replayed, so those are not.
func (c *Client) do(ctx context.Context, method, p string, body io.Reader, hdr map[string]string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.target(p), body)
		if err != nil {
			return nil, fmt.Errorf("build request: %w", err)
		}
		req.SetBasicAuth(c.username, c.password)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := c.http.Do(req)
		if err == nil {
			return resp, nil
		}
		if body != nil || attempt == 3 || ctx.Err() != nil {
			return nil, fmt.Errorf("%s: %w", strings.ToLower(method), err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond << attempt):
		}
	}
}

func finish(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
}

type multistatus struct {
	Responses []struct {
		Href      string `xml:"href"`
		Propstats []struct {
			Prop struct {
				Length   int64  `xml:"getcontentlength"`
				Modified string `xml:"getlastmodified"`
				Type     struct {
					Collection *struct{} `xml:"collection"`
				} `xml:"resourcetype"`
			} `xml:"prop"`
		} `xml:"propstat"`
	} `xml:"response"`
}

const propfindBody = `<?xml version="1.0"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/><D:getcontentlength/><D:getlastmodified/></D:prop></D:propfind>`

type found struct {
	path string
	Entry
}

func (c *Client) propfind(ctx context.Context, p, depth string) ([]found, error) {
	resp, err := c.do(ctx, "PROPFIND", p, strings.NewReader(propfindBody), map[string]string{"Depth": depth, "Content-Type": "application/xml"})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrMissing
	}
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("propfind %s: unexpected status %d", p, resp.StatusCode)
	}
	var ms multistatus
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&ms); err != nil {
		return nil, fmt.Errorf("propfind %s: %w", p, err)
	}
	var out []found
	for _, r := range ms.Responses {
		u, err := url.Parse(r.Href)
		if err != nil {
			continue
		}
		hp := strings.TrimSuffix(u.Path, "/")
		e := Entry{Name: path.Base(hp)}
		for _, ps := range r.Propstats {
			e.Dir = e.Dir || ps.Prop.Type.Collection != nil
			if ps.Prop.Length > 0 {
				e.Size = ps.Prop.Length
			}
			if t, err := http.ParseTime(ps.Prop.Modified); err == nil {
				e.Modified = t
			}
		}
		out = append(out, found{path: hp, Entry: e})
	}
	return out, nil
}

// List returns what is directly inside a folder (not the folder itself).
func (c *Client) List(ctx context.Context, p string) ([]Entry, error) {
	all, err := c.propfind(ctx, p, "1")
	if err != nil {
		return nil, err
	}
	self := strings.TrimSuffix(p, "/")
	var out []Entry
	for _, f := range all {
		if f.path == self || f.path == "" {
			continue
		}
		out = append(out, f.Entry)
	}
	return out, nil
}

// Stat describes one file or folder.
func (c *Client) Stat(ctx context.Context, p string) (Entry, error) {
	all, err := c.propfind(ctx, p, "0")
	if err != nil {
		return Entry{}, err
	}
	self := strings.TrimSuffix(p, "/")
	for _, f := range all {
		if f.path == self {
			return f.Entry, nil
		}
	}
	return Entry{}, ErrMissing
}

// Open streams a file's contents; the caller closes the reader.
func (c *Client) Open(ctx context.Context, p string) (io.ReadCloser, int64, error) {
	resp, err := c.do(ctx, "GET", p, nil, nil)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode == http.StatusNotFound {
		finish(resp)
		return nil, 0, ErrMissing
	}
	if resp.StatusCode != http.StatusOK {
		finish(resp)
		return nil, 0, fmt.Errorf("get %s: unexpected status %d", p, resp.StatusCode)
	}
	return resp.Body, resp.ContentLength, nil
}

// Put writes a file, replacing one with the same name; the caller decides
// about clashes. A missing parent folder is ErrMissing.
func (c *Client) Put(ctx context.Context, p string, body io.Reader) error {
	resp, err := c.do(ctx, "PUT", p, body, nil)
	if err != nil {
		return err
	}
	defer finish(resp)
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	case http.StatusNotFound, http.StatusConflict:
		return ErrMissing
	}
	return fmt.Errorf("put %s: unexpected status %d", p, resp.StatusCode)
}

// Mkdir makes one folder; one that already exists is fine.
func (c *Client) Mkdir(ctx context.Context, p string) error {
	resp, err := c.do(ctx, "MKCOL", p, nil, nil)
	if err != nil {
		return err
	}
	defer finish(resp)
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusMethodNotAllowed:
		return nil
	case http.StatusConflict, http.StatusNotFound:
		return ErrMissing
	}
	return fmt.Errorf("mkcol %s: unexpected status %d", p, resp.StatusCode)
}

// Move renames or moves; it never overwrites (ErrExists if the target is taken).
func (c *Client) Move(ctx context.Context, from, to string) error {
	resp, err := c.do(ctx, "MOVE", from, nil, map[string]string{"Destination": c.target(to), "Overwrite": "F"})
	if err != nil {
		return err
	}
	defer finish(resp)
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusPreconditionFailed:
		return ErrExists
	case http.StatusNotFound, http.StatusConflict:
		return ErrMissing
	}
	return fmt.Errorf("move %s: unexpected status %d", from, resp.StatusCode)
}

// Remove deletes a file or a folder with everything in it.
func (c *Client) Remove(ctx context.Context, p string) error {
	resp, err := c.do(ctx, "DELETE", p, nil, nil)
	if err != nil {
		return err
	}
	defer finish(resp)
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return ErrMissing
	}
	return fmt.Errorf("delete %s: unexpected status %d", p, resp.StatusCode)
}

// Exists says whether a file or folder is there.
func (c *Client) Exists(ctx context.Context, p string) (bool, error) {
	resp, err := c.do(ctx, "PROPFIND", p, strings.NewReader(propfindBody), map[string]string{"Depth": "0", "Content-Type": "application/xml"})
	if err != nil {
		return false, err
	}
	defer finish(resp)
	switch resp.StatusCode {
	case http.StatusMultiStatus:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("propfind %s: unexpected status %d", p, resp.StatusCode)
}
