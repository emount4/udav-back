package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/emount4/udav-back/internal/app/http/response"
	"github.com/emount4/udav-back/internal/core/apperror"
	"github.com/emount4/udav-back/internal/core/logger"
	"github.com/emount4/udav-back/internal/features/auth/domain"
)

type AccessVerifier interface {
	VerifyAccess(context.Context, string) (string, error)
}

type IdentityVerifier interface {
	VerifyIdentity(context.Context, string) (domain.SessionIdentity, error)
}

var errMissingBearer = apperror.New(apperror.Unauthenticated, "INVALID_ACCESS_TOKEN", "Нужен действующий access-токен")

func RequireAccess(verifier AccessVerifier, log logger.Logger, next func(http.ResponseWriter, *http.Request, string)) http.Handler {
	return requireBearer(func(ctx context.Context, token string) (string, error) {
		return verifier.VerifyAccess(ctx, token)
	}, log, next)
}

func RequireIdentity(verifier IdentityVerifier, log logger.Logger, next func(http.ResponseWriter, *http.Request, domain.SessionIdentity)) http.Handler {
	return requireBearer(func(ctx context.Context, token string) (domain.SessionIdentity, error) {
		return verifier.VerifyIdentity(ctx, token)
	}, log, next)
}

func requireBearer[T any](verify func(context.Context, string) (T, error), log logger.Logger, next func(http.ResponseWriter, *http.Request, T)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fields := strings.Fields(r.Header.Get("Authorization"))
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			response.WriteError(w, r, log, errMissingBearer)
			return
		}
		identity, err := verify(r.Context(), fields[1])
		if err != nil {
			var expected *apperror.Error
			if errors.As(err, &expected) && expected.Kind() == apperror.Unauthenticated {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			response.WriteError(w, r, log, err)
			return
		}
		next(w, r, identity)
	})
}
