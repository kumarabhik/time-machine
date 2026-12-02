package httpapi

import (
	"context"
	"errors"

	"timemachine/backend/internal/access"
	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
)

// GetMe reports the caller's organization, role and permissions (P2-21).
func (s *Server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	p, _ := auth.FromContext(ctx)
	out := gen.GetMe200JSONResponse{
		TokenKind: gen.User, ProjectId: p.ProjectID, OrganizationId: p.OrganizationID,
		CanCreatePr: auth.Can(p, auth.PermCreatePR), Permissions: []gen.MePermissions{},
	}
	if p.Kind == auth.KindGuest {
		out.TokenKind = gen.Guest
	}
	if p.UserID != "" {
		out.UserId = &p.UserID
	}
	if p.Role != "" {
		r := gen.MeRole(p.Role)
		out.Role = &r
	}
	for _, perm := range auth.AllPermissions {
		if auth.Can(p, perm) {
			out.Permissions = append(out.Permissions, gen.MePermissions(perm))
		}
	}
	return out, nil
}

// sameOrganization hides another organization: its ID is answered like an unknown one (404).
func sameOrganization(ctx context.Context, org string) bool {
	p, ok := auth.FromContext(ctx)
	return ok && p.OrganizationID != "" && p.OrganizationID == org
}

func toMember(m access.Member) gen.Member {
	return gen.Member{UserId: m.UserID, Email: m.Email, Name: m.Name, Role: gen.MemberRole(m.Role), CanCreatePr: m.CanCreatePR}
}

// ListMembers lists the caller's organization (configure).
func (s *Server) ListMembers(ctx context.Context, req gen.ListMembersRequestObject) (gen.ListMembersResponseObject, error) {
	if !sameOrganization(ctx, req.OrganizationId) {
		return gen.ListMembers404JSONResponse{NotFoundJSONResponse: notFound(ctx, "organization")}, nil
	}
	ms, err := s.Access.List(ctx, req.OrganizationId)
	if err != nil {
		return nil, err
	}
	out := gen.ListMembers200JSONResponse{OrganizationId: req.OrganizationId, Items: []gen.Member{}}
	for _, m := range ms {
		out.Items = append(out.Items, toMember(m))
	}
	return out, nil
}

// SetMember adds an existing user or changes its role and PR grant (configure).
func (s *Server) SetMember(ctx context.Context, req gen.SetMemberRequestObject) (gen.SetMemberResponseObject, error) {
	if !sameOrganization(ctx, req.OrganizationId) {
		return gen.SetMember404JSONResponse{NotFoundJSONResponse: notFound(ctx, "organization")}, nil
	}
	pr := req.Body.CanCreatePr != nil && *req.Body.CanCreatePr
	m, err := s.Access.Set(ctx, req.OrganizationId, req.UserId, auth.Role(req.Body.Role), pr)
	switch {
	case errors.Is(err, access.ErrNotFound):
		return gen.SetMember404JSONResponse{NotFoundJSONResponse: notFound(ctx, "user")}, nil
	case errors.Is(err, access.ErrLastAdmin):
		return gen.SetMember409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, "LAST_ADMIN", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	return gen.SetMember200JSONResponse(toMember(m)), nil
}

// RemoveMember removes a membership (configure).
func (s *Server) RemoveMember(ctx context.Context, req gen.RemoveMemberRequestObject) (gen.RemoveMemberResponseObject, error) {
	if !sameOrganization(ctx, req.OrganizationId) {
		return gen.RemoveMember404JSONResponse{NotFoundJSONResponse: notFound(ctx, "organization")}, nil
	}
	err := s.Access.Remove(ctx, req.OrganizationId, req.UserId)
	switch {
	case errors.Is(err, access.ErrNotFound):
		return gen.RemoveMember404JSONResponse{NotFoundJSONResponse: notFound(ctx, "membership")}, nil
	case errors.Is(err, access.ErrLastAdmin):
		return gen.RemoveMember409JSONResponse{ConflictJSONResponse: gen.ConflictJSONResponse(errBody(ctx, "LAST_ADMIN", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	return gen.RemoveMember204Response{}, nil
}
