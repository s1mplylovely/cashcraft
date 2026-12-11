// gRPC-адаптер Auth
package grpcserver

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	authv1 "auth/proto/auth/v1"

	"auth/internal/service"
)

type Server struct {
	authv1.UnimplementedAuthServiceServer
	svc *service.Service
}

func New(svc *service.Service) *Server { return &Server{svc: svc} }

func toStatus(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, service.ErrEmailExists):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, service.ErrInvalidCredentials):
		return status.Error(codes.Unauthenticated, err.Error())
	case errors.Is(err, service.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func (s *Server) Register(ctx context.Context, req *authv1.RegisterRequest) (*authv1.TokenResponse, error) {
	tok, id, err := s.svc.Register(ctx, req.GetEmail(), req.GetPassword())
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.TokenResponse{Token: tok, UserId: int64(id)}, nil
}

func (s *Server) Login(ctx context.Context, req *authv1.LoginRequest) (*authv1.TokenResponse, error) {
	tok, id, err := s.svc.Login(ctx, req.GetEmail(), req.GetPassword())
	if err != nil {
		return nil, toStatus(err)
	}
	return &authv1.TokenResponse{Token: tok, UserId: int64(id)}, nil
}
