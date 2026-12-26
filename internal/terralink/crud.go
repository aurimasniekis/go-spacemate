package terralink

import (
	"context"
	"log/slog"

	"github.com/aurimasniekis/go-x/auth/rbac"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// CRUD serves a resource whose state is the struct S. The functions work like
// those of the HTTP API; what they return is the state Terraform keeps.
type CRUD[S any] struct {
	// What names the resource in messages, such as "a space".
	What        string
	Schema      schema.Resource
	Read, Write rbac.Permission
	Create      func(ctx context.Context, cfg S) (S, error)
	Get         func(ctx context.Context, prior S) (S, error)
	Update      func(ctx context.Context, cfg, prior S) (S, error)
	Delete      func(ctx context.Context, prior S) error
	// Identify returns a state that Get can complete from an import ID.
	Identify func(id string) (S, error)
	Log      *slog.Logger
}

// Add registers the resource.
func (c CRUD[S]) Add(l *link.Link, name string) error { return l.Resource(name, c.Schema, crud[S]{c}) }

type crud[S any] struct{ c CRUD[S] }

func (h crud[S]) fail(ctx context.Context, verb string, err error) error {
	return Fail(ctx, h.c.Log, verb+" "+h.c.What, err, h.c.Schema.Attributes)
}

func (h crud[S]) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	if err := Allow(ctx, h.c.Write); err != nil {
		return nil, err
	}
	var cfg S
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	s, err := h.c.Create(ctx, cfg)
	if err != nil {
		return nil, h.fail(ctx, "create", err)
	}
	return &link.CreateResponse{State: s}, nil
}

func (h crud[S]) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	if err := Allow(ctx, h.c.Read); err != nil {
		return nil, err
	}
	var prior S
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	s, err := h.c.Get(ctx, prior)
	if err != nil {
		return nil, h.fail(ctx, "read", err)
	}
	return &link.ReadResponse{State: s}, nil
}

func (h crud[S]) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
	if err := Allow(ctx, h.c.Write); err != nil {
		return nil, err
	}
	var cfg, prior S
	if err := req.Planned.Decode(&cfg); err != nil {
		return nil, err
	}
	if err := req.Prior.Decode(&prior); err != nil {
		return nil, err
	}
	s, err := h.c.Update(ctx, cfg, prior)
	if err != nil {
		return nil, h.fail(ctx, "change", err)
	}
	return &link.UpdateResponse{State: s}, nil
}

func (h crud[S]) Delete(ctx context.Context, req *link.DeleteRequest) error {
	if err := Allow(ctx, h.c.Write); err != nil {
		return err
	}
	var prior S
	if err := req.Prior.Decode(&prior); err != nil {
		return err
	}
	return h.fail(ctx, "remove", h.c.Delete(ctx, prior))
}

func (h crud[S]) Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error) {
	if err := Allow(ctx, h.c.Read); err != nil {
		return nil, err
	}
	s, err := h.c.Identify(req.ID)
	if err == nil {
		s, err = h.c.Get(ctx, s)
	}
	if err != nil {
		return nil, h.fail(ctx, "import", err)
	}
	return &link.ImportResponse{State: s}, nil
}
