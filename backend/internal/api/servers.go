package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/servers"
	"it-platform/backend/internal/syslog"
)

type ServerView struct {
	ID      int      `json:"id"`
	Name    string   `json:"name"`
	Address string   `json:"address"`
	Status  string   `json:"status"` // waiting | online | offline
	Modules []string `json:"modules"`
	// FreeDiskGB is 0 when it couldn't be read.
	FreeDiskGB float64 `json:"free_disk_gb"`
}

type ListServersInput struct {
	SessionToken string `cookie:"itp_session"`
}

type ListServersOutput struct {
	Body struct {
		Servers []ServerView `json:"servers"`
	}
}

type AddServerInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Name string `json:"name"`
		// PanelURL is the address the admin has ITBox open on; the new
		// server calls back to it.
		PanelURL string `json:"panel_url"`
	}
}

type JoinCommandInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           int    `path:"id"`
	Body         struct {
		PanelURL string `json:"panel_url"`
	}
}

type JoinCommandOutput struct {
	Body struct {
		ID      int    `json:"id"`
		Command string `json:"command"`
		Minutes int    `json:"minutes"`
	}
}

type ServerIDInput struct {
	SessionToken string `cookie:"itp_session"`
	ID           int    `path:"id"`
}

func serverError(msg string, err error) huma.StatusError {
	if errors.Is(err, servers.ErrInvalid) {
		return huma.Error400BadRequest(err.Error())
	}
	return internalError(msg, err)
}

// A server can't call back to an address that only means "this computer".
func checkPanelURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return huma.Error400BadRequest("Open ITBox by its office-network address, then add the server.")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback()) {
		return huma.Error400BadRequest("Open ITBox by its office-network address, then add the server.")
	}
	return nil
}

func (s *Server) joinCommand(ctx context.Context, id int, token, panelURL string) (*JoinCommandOutput, error) {
	keys, err := s.Servers.Keys(ctx)
	if err != nil {
		return nil, internalError("create the server link keys", err)
	}
	address, err := s.Docker.HostPrimaryIP(ctx)
	if err != nil {
		return nil, internalError("read this server's address", err)
	}
	command, err := servers.Command(panelURL, token, id, address, keys)
	if err != nil {
		return nil, serverError("write the join command", err)
	}
	out := &JoinCommandOutput{}
	out.Body.ID, out.Body.Command, out.Body.Minutes = id, command, int(servers.JoinWindow.Minutes())
	return out, nil
}

func (s *Server) serverViews(ctx context.Context) ([]ServerView, error) {
	list, err := s.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]ServerView, len(list))
	var wg sync.WaitGroup
	for i, w := range list {
		views[i] = ServerView{ID: w.ID, Name: w.Name, Address: w.Address, Status: "waiting", Modules: append([]string{}, w.Modules...)}
		if !w.Joined {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			check, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			free, err := s.Docker.On("ssh://root@" + w.LinkIP()).FreeDiskGB(check)
			if err != nil {
				views[i].Status = "offline"
				return
			}
			views[i].Status, views[i].FreeDiskGB = "online", free
		}()
	}
	wg.Wait()
	return views, nil
}

func registerServers(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "list-servers", Method: "GET", Path: "/api/servers",
		Summary: "List the second servers",
	}, func(ctx context.Context, in *ListServersInput) (*ListServersOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		views, err := s.serverViews(ctx)
		if err != nil {
			return nil, internalError("list servers", err)
		}
		out := &ListServersOutput{}
		out.Body.Servers = views
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "add-server", Method: "POST", Path: "/api/servers",
		Summary: "Add a second server and get the command that connects it",
	}, func(ctx context.Context, in *AddServerInput) (*JoinCommandOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := checkPanelURL(in.Body.PanelURL); err != nil {
			return nil, err
		}
		w, token, err := s.Servers.Add(ctx, in.Body.Name)
		if err != nil {
			return nil, serverError("add the server", err)
		}
		return s.joinCommand(ctx, w.ID, token, in.Body.PanelURL)
	})

	huma.Register(api, huma.Operation{
		OperationID: "server-join-command", Method: "POST", Path: "/api/servers/{id}/command",
		Summary: "Make a new join command for a server",
	}, func(ctx context.Context, in *JoinCommandInput) (*JoinCommandOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := checkPanelURL(in.Body.PanelURL); err != nil {
			return nil, err
		}
		token, err := s.Servers.NewToken(ctx, in.ID)
		if err != nil {
			return nil, serverError("make a join command", err)
		}
		return s.joinCommand(ctx, in.ID, token, in.Body.PanelURL)
	})

	huma.Register(api, huma.Operation{
		OperationID: "remove-server", Method: "DELETE", Path: "/api/servers/{id}",
		Summary: "Remove a server that has no modules",
	}, func(ctx context.Context, in *ServerIDInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		if err := s.Servers.Remove(ctx, in.ID); err != nil {
			return nil, serverError("remove the server", err)
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}

// The two addresses a joining server uses. It has no login: the script is the
// same for everyone, and joining takes a one-time code.
func (s *Server) serveJoinScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript")
	_, _ = w.Write(servers.Script)
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if s.Servers == nil || r.ParseForm() != nil {
		http.Error(w, "Bad request.", http.StatusBadRequest)
		return
	}
	f := r.PostForm
	worker, err := s.Servers.Join(r.Context(), f.Get("token"), f.Get("public_key"), f.Get("host_key"), f.Get("address"))
	if errors.Is(err, servers.ErrInvalid) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if err != nil {
		internalError("connect a server", err)
		http.Error(w, "ITBox couldn't finish connecting this server. See its System log.", http.StatusInternalServerError)
		return
	}
	syslog.Info("platform", "Server %q connected from %s", worker.Name, worker.Address)
	_, _ = w.Write([]byte("Connected as " + worker.Name + "."))
}
