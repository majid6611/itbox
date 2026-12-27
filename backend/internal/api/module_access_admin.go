package api

import (
	"context"
	"fmt"
	"log"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/directory"
)

type accessModule struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type GetAccessInput struct {
	SessionToken string `cookie:"itp_session"`
}

type GetAccessOutput struct {
	Body struct {
		Modules []accessModule `json:"modules"`
		Groups  []string       `json:"groups"`
		Off     []access.Off   `json:"off"`
	}
}

type SetAccessInput struct {
	SessionToken string `cookie:"itp_session"`
	Body         struct {
		Off []access.Off `json:"off"`
	}
}

// accessModules are the installed modules an admin can tick.
func (s *Server) accessModules(ctx context.Context) ([]accessModule, error) {
	if s.installedAccessModules != nil {
		return s.installedAccessModules(ctx)
	}
	out := []accessModule{}
	for _, id := range access.Modules {
		st, ok, err := s.Modules.GetInstalled(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok || st.Status == "not_installed" {
			continue
		}
		name := id
		if m, ok := s.Registry.Get(id); ok {
			name = m.Name
		}
		out = append(out, accessModule{ID: id, Name: name})
	}
	return out, nil
}

func (s *Server) accessGroups(ctx context.Context) ([]directory.Group, error) {
	if s.groupLister != nil {
		return s.groupLister(ctx)
	}
	if _, available, err := s.directoryClient(ctx); err != nil || !available {
		return nil, err // without the Identity module there are no groups
	}
	return s.ListGroups(ctx)
}

// revokingChat runs a change to tick boxes or memberships and, if it takes chat
// away from anyone, restarts chat: a chat window keeps its live connection, and
// nginx only checks when one is opened.
func (s *Server) revokingChat(ctx context.Context, change func() error) error {
	s.Access.Invalidate()
	before, beforeErr := s.Access.DeniedUsers(ctx, "chat")
	changeErr := change()
	// Also after a failed change: it may have partly happened.
	s.Access.Invalidate()
	after, afterErr := s.Access.DeniedUsers(ctx, "chat")
	lost := beforeErr != nil || afterErr != nil ||
		slices.ContainsFunc(after, func(u string) bool { return !slices.Contains(before, u) })
	if !lost {
		return changeErr
	}
	if err := s.restartChatModule(ctx); err != nil {
		log.Printf("module access: restart chat: %v", err)
		if changeErr == nil {
			return huma.Error500InternalServerError("The change is saved, but chat couldn't be restarted. Restart the Chat module so people who lost it are disconnected.")
		}
	}
	return changeErr
}

func (s *Server) restartChatModule(ctx context.Context) error {
	if s.restartChat != nil {
		return s.restartChat(ctx)
	}
	st, ok, err := s.Modules.GetInstalled(ctx, "chat")
	// "error" too: its containers, and open chat windows, may well be running.
	if err != nil || !ok || (st.Status != "running" && st.Status != "error") {
		return err
	}
	if err := s.Docker.RestartContainer(ctx, s.Modules.ContainerName("chat", "chat")); err != nil {
		return fmt.Errorf("restart chat: %w", err)
	}
	return nil
}

func registerAccess(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "get-module-access",
		Method:      "GET",
		Path:        "/api/access",
		Summary:     "Which modules each group may use",
	}, func(ctx context.Context, in *GetAccessInput) (*GetAccessOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		modules, err := s.accessModules(ctx)
		if err != nil {
			return nil, internalError("list modules", err)
		}
		groups, err := s.accessGroups(ctx)
		if err != nil {
			return nil, internalError("list groups", err)
		}
		off, err := s.Access.List(ctx)
		if err != nil {
			return nil, internalError("read module access", err)
		}
		out := &GetAccessOutput{}
		out.Body.Modules = modules
		out.Body.Groups = []string{}
		for _, g := range groups {
			out.Body.Groups = append(out.Body.Groups, g.Name)
		}
		slices.Sort(out.Body.Groups)
		out.Body.Off = append([]access.Off{}, off...)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "set-module-access",
		Method:      "PUT",
		Path:        "/api/access",
		Summary:     "Set which modules each group may not use",
	}, func(ctx context.Context, in *SetAccessInput) (*ModuleActionOutput, error) {
		if _, err := s.requireAuth(ctx, in.SessionToken); err != nil {
			return nil, err
		}
		modules, err := s.accessModules(ctx)
		if err != nil {
			return nil, internalError("list modules", err)
		}
		ids := []string{}
		for _, m := range modules {
			ids = append(ids, m.ID)
		}
		groups, err := s.accessGroups(ctx)
		if err != nil {
			return nil, internalError("list groups", err)
		}
		for _, o := range in.Body.Off {
			if !slices.Contains(ids, o.Module) {
				return nil, huma.Error400BadRequest("unknown module " + o.Module)
			}
			if !slices.ContainsFunc(groups, func(g directory.Group) bool { return g.Name == o.Group }) {
				return nil, huma.Error400BadRequest("unknown group " + o.Group)
			}
		}
		if err := s.revokingChat(ctx, func() error {
			if err := s.Access.Replace(ctx, ids, in.Body.Off); err != nil {
				return internalError("save module access", err)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		out := &ModuleActionOutput{}
		out.Body.Success = true
		return out, nil
	})
}
