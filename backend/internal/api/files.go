package api

// The employee web file browser: list, search, download, upload, folders,
// rename, delete (to a Trash) and restore, for the File Share module. The
// behaviour and the "who may see which folder" rule live in internal/filebrowser
// and internal/webdavfs; this file is auth, wiring and error wording.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/webdavfs"
)

const (
	fileshareID       = "fileshare-webdav"
	trashKeepFor      = 30 * 24 * time.Hour
	maxUploadBytes    = 4 << 30
	errTextNotFound   = "That folder or file wasn't found."
	errTextNameTaken  = "A file with that name is already here."
	errTextBadName    = "That name can't be used. Names can't be empty or contain / or \\."
	errTextShareDown  = "The file share isn't available right now."
	errTextSomethingW = "Something went wrong. Try again."
)

var errFileShareDown = huma.Error503ServiceUnavailable(errTextShareDown)

// fileError turns what the browser returns into a plain sentence and status.
// Errors that already carry a status (like a 401) pass through.
func fileError(err error) error {
	var se huma.StatusError
	switch {
	case errors.As(err, &se):
		return err
	case errors.Is(err, webdavfs.ErrNotAllowed), errors.Is(err, webdavfs.ErrMissing):
		return huma.Error404NotFound(errTextNotFound)
	case errors.Is(err, webdavfs.ErrExists):
		return huma.Error409Conflict(errTextNameTaken)
	case errors.Is(err, filebrowser.ErrBadName):
		return huma.Error400BadRequest(errTextBadName)
	}
	return internalError("file share", err)
}

// contentDisposition builds a download header that is safe for any file name.
func contentDisposition(name string) string {
	name = strings.NewReplacer("\r", "_", "\n", "_", "\x00", "_").Replace(name)
	if h := mime.FormatMediaType("attachment", map[string]string{"filename": name}); h != "" {
		return h
	}
	return "attachment"
}

func (s *Server) fileIndex() *filebrowser.Index {
	s.fileIdxOnce.Do(func() { s.fileIdx = filebrowser.NewIndex() })
	return s.fileIdx
}

// fileshareClient is the admin-level WebDAV client, or errFileShareDown when
// the module isn't installed and running.
func (s *Server) fileshareClient(ctx context.Context) (*webdavfs.Client, error) {
	status, ok, err := s.Modules.GetInstalled(ctx, fileshareID)
	if err != nil {
		return nil, internalError("check file share module", err)
	}
	if !ok || status.Status != "running" {
		return nil, errFileShareDown
	}
	addr := s.Modules.ServiceAddr(fileshareID, "webdav", 6065)
	return webdavfs.NewClient("http://"+addr, status.Config["admin_username"], status.Config["admin_password"]), nil
}

// fileBrowser checks the employee's session, looks up their group right now
// (so a move to another group applies at once) and returns their browser.
func (s *Server) fileBrowser(ctx context.Context, sessionToken string) (*filebrowser.Browser, error) {
	username, err := s.requireEmployeeAuth(ctx, sessionToken)
	if err != nil {
		return nil, err
	}
	c, err := s.fileshareClient(ctx)
	if err != nil {
		return nil, err
	}
	group, err := s.employeeGroup(ctx, username)
	if err != nil {
		return nil, internalError("look up group", err)
	}
	return filebrowser.New(c, username, group, s.fileIndex()), nil
}

type FileItemOut struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Dir      bool   `json:"dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
}

func fileItemsOut(items []filebrowser.Item) []FileItemOut {
	out := make([]FileItemOut, 0, len(items))
	for _, i := range items {
		o := FileItemOut{Name: i.Name, Label: i.Label, Dir: i.Dir, Size: i.Size}
		if !i.Modified.IsZero() {
			o.Modified = i.Modified.UTC().Format(time.RFC3339)
		}
		out = append(out, o)
	}
	return out
}

type TrashItemOut struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Dir     bool   `json:"dir"`
	Size    int64  `json:"size"`
	Deleted string `json:"deleted"`
	From    string `json:"from"`
}

type ListFilesInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Path         string `query:"path" doc:"folder to show; empty is the top (My files, the group folder, Shared)"`
}
type ListFilesOutput struct {
	Body struct {
		Items []FileItemOut `json:"items"`
	}
}

type SearchFilesInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Q            string `query:"q"`
}
type SearchFilesOutput struct {
	Body struct {
		Results []FileItemOut `json:"results"`
		Partial bool          `json:"partial"`
	}
}

type RecentFilesInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}
type RecentFilesOutput struct {
	Body struct {
		Files []FileItemOut `json:"files"`
	}
}

type DownloadFileInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Path         string `query:"path"`
}

type FolderBody struct {
	Path string `json:"path" doc:"the folder to make it in"`
	Name string `json:"name"`
}
type FolderInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         FolderBody
}

type RenameBody struct {
	Path string `json:"path"`
	Name string `json:"name" doc:"the new name"`
}
type RenameInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         RenameBody
}

type DeleteBody struct {
	Path string `json:"path"`
}
type DeleteInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         DeleteBody
}

type FilesDoneOutput struct {
	Body struct {
		Success bool `json:"success"`
	}
}

type TrashListInput struct {
	SessionToken string `cookie:"itp_employee_session"`
}
type TrashListOutput struct {
	Body struct {
		Items []TrashItemOut `json:"items"`
	}
}

type RestoreBody struct {
	ID string `json:"id"`
}
type RestoreInput struct {
	SessionToken string `cookie:"itp_employee_session"`
	Body         RestoreBody
}
type RestoreOutput struct {
	Body struct {
		Path string `json:"path"`
	}
}

func filesDone() *FilesDoneOutput {
	out := &FilesDoneOutput{}
	out.Body.Success = true
	return out
}

func registerFiles(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-files", Method: "GET", Path: "/api/portal/files",
		Summary: "List a folder in the employee's file share",
	}, func(ctx context.Context, in *ListFilesInput) (*ListFilesOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		items, err := b.List(ctx, in.Path)
		if err != nil {
			return nil, fileError(err)
		}
		out := &ListFilesOutput{}
		out.Body.Items = fileItemsOut(items)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "search-files", Method: "GET", Path: "/api/portal/files/search",
		Summary: "Find files and folders by name",
	}, func(ctx context.Context, in *SearchFilesInput) (*SearchFilesOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		results, partial, err := b.Search(ctx, in.Q)
		if err != nil {
			return nil, fileError(err)
		}
		out := &SearchFilesOutput{}
		out.Body.Results, out.Body.Partial = fileItemsOut(results), partial
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "recent-files", Method: "GET", Path: "/api/portal/files/recent",
		Summary: "The files changed most recently in the person's folders",
	}, func(ctx context.Context, in *RecentFilesInput) (*RecentFilesOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		files, err := b.Recent(ctx, 5)
		if err != nil {
			return nil, fileError(err)
		}
		out := &RecentFilesOutput{}
		out.Body.Files = fileItemsOut(files)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "download-file", Method: "GET", Path: "/api/portal/files/download",
		Summary: "Download one file",
	}, func(ctx context.Context, in *DownloadFileInput) (*huma.StreamResponse, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		rc, size, name, err := b.Open(ctx, in.Path)
		if err != nil {
			return nil, fileError(err)
		}
		return &huma.StreamResponse{Body: func(hctx huma.Context) {
			defer rc.Close()
			hctx.SetHeader("Content-Type", "application/octet-stream")
			hctx.SetHeader("X-Content-Type-Options", "nosniff")
			hctx.SetHeader("Content-Disposition", contentDisposition(name))
			if size >= 0 {
				hctx.SetHeader("Content-Length", strconv.FormatInt(size, 10))
			}
			_, _ = io.Copy(hctx.BodyWriter(), rc)
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "new-folder", Method: "POST", Path: "/api/portal/files/folder",
		Summary: "Make a folder",
	}, func(ctx context.Context, in *FolderInput) (*FilesDoneOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := b.NewFolder(ctx, in.Body.Path, in.Body.Name); err != nil {
			return nil, fileError(err)
		}
		return filesDone(), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "rename-file", Method: "POST", Path: "/api/portal/files/rename",
		Summary: "Rename a file or folder",
	}, func(ctx context.Context, in *RenameInput) (*FilesDoneOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := b.Rename(ctx, in.Body.Path, in.Body.Name); err != nil {
			return nil, fileError(err)
		}
		return filesDone(), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-file", Method: "POST", Path: "/api/portal/files/delete",
		Summary: "Move a file or folder to the Trash",
	}, func(ctx context.Context, in *DeleteInput) (*FilesDoneOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		if err := b.Delete(ctx, in.Body.Path); err != nil {
			return nil, fileError(err)
		}
		return filesDone(), nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "list-trash", Method: "GET", Path: "/api/portal/files/trash",
		Summary: "The employee's own deleted files, newest first",
	}, func(ctx context.Context, in *TrashListInput) (*TrashListOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		items, err := b.Trash(ctx)
		if err != nil {
			return nil, fileError(err)
		}
		out := &TrashListOutput{}
		out.Body.Items = make([]TrashItemOut, 0, len(items))
		for _, t := range items {
			out.Body.Items = append(out.Body.Items, TrashItemOut{ID: t.ID, Name: t.Name, Dir: t.Dir, Size: t.Size, Deleted: t.Deleted.UTC().Format(time.RFC3339), From: t.From})
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "restore-trash", Method: "POST", Path: "/api/portal/files/trash/restore",
		Summary: "Put a deleted file or folder back",
	}, func(ctx context.Context, in *RestoreInput) (*RestoreOutput, error) {
		b, err := s.fileBrowser(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		to, err := b.Restore(ctx, in.Body.ID)
		if err != nil {
			return nil, fileError(err)
		}
		out := &RestoreOutput{}
		out.Body.Path = to
		return out, nil
	})
}

// handleFileUpload streams one file straight to the file share. It is a plain
// route, not a huma operation, because huma would read the whole body into
// memory first. PUT /api/portal/files/upload?path=<folder>&name=<file name>
func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	token := ""
	if c, err := r.Cookie(employeeSessionCookieName); err == nil {
		token = c.Value
	}
	b, err := s.fileBrowser(r.Context(), token)
	if err != nil {
		writeFileError(w, err)
		return
	}
	q := r.URL.Query()
	saved, err := b.Upload(r.Context(), q.Get("path"), q.Get("name"), http.MaxBytesReader(w, r.Body, maxUploadBytes))
	if err != nil {
		writeFileError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"name": saved})
}

// writeFileError answers a plain-route request (the upload) in the same JSON
// shape the other endpoints use. It takes the raw error: "too big" has to be
// recognised before fileError turns it into a generic 500.
func writeFileError(w http.ResponseWriter, err error) {
	status, text := http.StatusInternalServerError, errTextSomethingW
	var tooBig *http.MaxBytesError
	var se huma.StatusError
	if errors.As(err, &tooBig) {
		status, text = http.StatusRequestEntityTooLarge, "That file is too big to upload here."
	} else if errors.As(fileError(err), &se) {
		status, text = se.GetStatus(), se.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"detail": text})
}

// ---- background: purge the Trash, and roll the .trash rule out to old installs ----

// startTrashPurge removes items that have been in the Trash for over 30 days.
func (s *Server) startTrashPurge(ctx context.Context) {
	go func() {
		wait := 2 * time.Minute
		for {
			if !waitForRetry(ctx, wait) {
				return
			}
			wait = time.Hour
			c, err := s.fileshareClient(ctx)
			if err != nil {
				continue // module not installed or not running
			}
			if n, err := filebrowser.PurgeTrash(ctx, c, time.Now(), trashKeepFor); err != nil {
				log.Printf("file share trash purge: %v", err)
			} else if n > 0 {
				log.Printf("file share trash purge: removed %d items older than 30 days", n)
			}
		}
	}()
}

// rolloutTrashRule gives installs from before the web file browser the deny
// rule that keeps the Trash folder out of mounted drives. Rebuilding rules
// restarts the module, so it only happens when a rule is actually missing.
func (s *Server) rolloutTrashRule(ctx context.Context) {
	go func() {
		var once sync.Once
		for i := 0; i < 36; i++ { // the module may still be starting: try for ~3 minutes
			if !waitForRetry(ctx, 5*time.Second) {
				return
			}
			status, ok, err := s.Modules.GetInstalled(ctx, fileshareID)
			if err != nil || !ok || status.Status != "running" {
				continue
			}
			once.Do(func() {
				volume := s.Modules.VolumeName(fileshareID, "webdav_config")
				missing, err := webdavfs.MissingTrashRule(ctx, s.Docker, volume)
				if err != nil || !missing {
					if err != nil {
						log.Printf("file share trash rule check: %v", err)
					}
					return
				}
				dir, available, err := s.directoryClient(ctx)
				if err != nil || !available {
					return
				}
				usernames, groupOf, groupNames, err := webdavGroupContext(dir)
				if err != nil {
					log.Printf("file share trash rule: %v", err)
					return
				}
				if err := s.rebuildWebdavRules(ctx, usernames, groupOf, groupNames); err != nil {
					log.Printf("file share trash rule: %v", err)
				}
			})
			return
		}
	}()
}
