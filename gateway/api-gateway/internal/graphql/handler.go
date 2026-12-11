package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/99designs/gqlgen/graphql"
	gqlHandler "github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/gofrs/uuid/v5"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/config"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	pkgGraphQL "github.com/marees-godev/GoCart-Server/pkg/graphql"
	"github.com/marees-godev/GoCart-Server/pkg/logger"
	"github.com/marees-godev/GoCart-Server/pkg/middleware"
)

type contextKey string

const (
	userIDKey       contextKey = "userID"
	userRoleKey     contextKey = "userRole"
	HeaderXAdminKey string     = "X-Admin-Key"
)

type GraphQLRequest struct {
	Query         string                 `json:"query"`
	OperationName string                 `json:"operationName"`
	Variables     map[string]interface{} `json:"variables"`
}

type Handler struct {
	server http.Handler
	cfg    *config.Config
}

func NewHandler(es graphql.ExecutableSchema, cfg *config.Config) *Handler {
	srv := gqlHandler.NewDefaultServer(es)

	srv.AroundOperations(func(ctx context.Context, next graphql.OperationHandler) graphql.ResponseHandler {
		oc := graphql.GetOperationContext(ctx)
		opName := "anonymous"
		if oc != nil {
			if oc.OperationName != "" {
				opName = oc.OperationName
			} else if oc.Operation != nil && oc.Operation.Name != "" {
				opName = oc.Operation.Name
			}
		}

		start := time.Now()
		resHandler := next(ctx)
		duration := time.Since(start)

		var userID, role string
		if userCtx, ok := auth.UserFromContext(ctx); ok && userCtx != nil {
			userID = userCtx.UserID
			role = userCtx.Role
		} else {
			if uID, ok := ctx.Value(userIDKey).(string); ok {
				userID = uID
			}
			if r, ok := ctx.Value(userRoleKey).(string); ok {
				role = r
			}
		}

		reqID := middleware.GetRequestID(ctx)

		logger.FromContext(ctx).Info("GraphQL operation completed",
			"operation_name", opName,
			"request_id", reqID,
			"user_id", userID,
			"role", role,
			"duration", duration.String(),
			"duration_ms", float64(duration.Microseconds())/1000.0,
		)

		return resHandler
	})

	srv.SetErrorPresenter(func(ctx context.Context, e error) *gqlerror.Error {
		err := graphql.DefaultErrorPresenter(ctx, e)

		var gqlErr *gqlerror.Error
		if errors.As(e, &gqlErr) && gqlErr.Path == nil {
			if err.Extensions == nil {
				err.Extensions = make(map[string]interface{})
			}
			if _, exists := err.Extensions["code"]; !exists {
				err.Extensions["code"] = appErrors.CodeUnprocessableEntity
			}

			opName := "anonymous"
			if oc := graphql.GetOperationContext(ctx); oc != nil {
				if oc.OperationName != "" {
					opName = oc.OperationName
				} else if oc.Operation != nil && oc.Operation.Name != "" {
					opName = oc.Operation.Name
				}
			}

			logger.FromContext(ctx).Warn("GraphQL operation validation error",
				"operation_name", opName,
				"error_code", appErrors.CodeUnprocessableEntity,
				"request_id", middleware.GetRequestID(ctx),
				"error", e.Error(),
			)
			return err
		}

		appErr := appErrors.AsAppError(e)
		errorCode := "INTERNAL_SERVER_ERROR"
		if appErr != nil {
			if err.Extensions == nil {
				err.Extensions = make(map[string]interface{})
			}
			err.Extensions["code"] = appErr.Code
			err.Message = appErr.ClientMessage()
			errorCode = appErr.Code
		}

		oc := graphql.GetOperationContext(ctx)
		opName := "anonymous"
		if oc != nil {
			if oc.OperationName != "" {
				opName = oc.OperationName
			} else if oc.Operation != nil && oc.Operation.Name != "" {
				opName = oc.Operation.Name
			}
		}

		var userID, role string
		if userCtx, ok := auth.UserFromContext(ctx); ok && userCtx != nil {
			userID = userCtx.UserID
			role = userCtx.Role
		}

		errLogMsg := e.Error()
		if appErr != nil {
			errLogMsg = appErr.Error()
		}

		logger.FromContext(ctx).Warn("GraphQL operation error",
			"operation_name", opName,
			"error_code", errorCode,
			"request_id", middleware.GetRequestID(ctx),
			"user_id", userID,
			"role", role,
			"error", errLogMsg,
		)

		return err
	})

	return &Handler{
		server: srv,
		cfg:    cfg,
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx := r.Context()
	adminKey := r.Header.Get(HeaderXAdminKey)

	if adminKey != "" {
		expectedKey := ""
		adminID := ""
		if h.cfg != nil {
			expectedKey = h.cfg.AdminAPIKey
			adminID = h.cfg.AdminUserID
		}
		if adminID == "" {
			adminID = "admin"
		}

		if expectedKey != "" && adminKey == expectedKey {
			userCtx := &auth.UserContext{
				UserID: adminID,
				Role:   "ADMIN",
			}
			ctx = auth.WithUser(ctx, userCtx)
			ctx = context.WithValue(ctx, userIDKey, userCtx.UserID)
			ctx = context.WithValue(ctx, userRoleKey, userCtx.Role)

			reqID := middleware.GetRequestID(ctx)
			if reqID == "" {
				reqID = r.Header.Get(middleware.HeaderXRequestID)
				if reqID == "" {
					reqID = r.Header.Get(middleware.HeaderXCorrelationID)
				}
				if reqID == "" {
					reqID = uuid.Must(uuid.NewV7()).String()
				}
				ctx = logger.WithRequestID(ctx, reqID)
				ctx = logger.WithCorrelationID(ctx, reqID)
			}
			r = r.WithContext(ctx)
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			appErr := appErrors.Unauthorized("invalid admin API key")
			gqlErr := pkgGraphQL.FormatError(ctx, appErr)
			_ = json.NewEncoder(w).Encode(pkgGraphQL.GraphQLErrorResponse{
				Errors: []pkgGraphQL.GraphQLError{gqlErr},
			})
			return
		}
	} else {
		authHeader := r.Header.Get("Authorization")
		secret := "gocart-secret-key-change-in-production"
		if h.cfg != nil && h.cfg.JWT.Secret != "" {
			secret = h.cfg.JWT.Secret
		}

		if authHeader != "" {
			trimmed := strings.TrimSpace(authHeader)
			if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") {
				authHeader = "Bearer " + strings.TrimSpace(trimmed[7:])
			} else if strings.Count(trimmed, ".") == 2 {
				authHeader = "Bearer " + trimmed
			}
			userCtx, err := auth.ValidateToken(authHeader, secret)
			if err != nil {
				logger.FromContext(ctx).Warn("JWT validation failed", "error", err.Error())
			} else if userCtx != nil {
				ctx = auth.WithUser(ctx, userCtx)
				ctx = context.WithValue(ctx, userIDKey, userCtx.UserID)
				ctx = context.WithValue(ctx, userRoleKey, userCtx.Role)
				r = r.WithContext(ctx)
			}
		}
	}

	h.server.ServeHTTP(w, r)
}

func (h *Handler) HandleQuery(c *fiber.Ctx) error {
	ctx := c.UserContext()
	if ctx == nil {
		ctx = c.Context()
	}

	adminKey := c.Get(HeaderXAdminKey)

	if adminKey != "" {
		expectedKey := ""
		adminID := ""
		if h.cfg != nil {
			expectedKey = h.cfg.AdminAPIKey
			adminID = h.cfg.AdminUserID
		}
		if adminID == "" {
			adminID = "admin"
		}

		if expectedKey != "" && adminKey == expectedKey {
			userCtx := &auth.UserContext{
				UserID: adminID,
				Role:   "ADMIN",
			}
			ctx = auth.WithUser(ctx, userCtx)
			ctx = context.WithValue(ctx, userIDKey, userCtx.UserID)
			ctx = context.WithValue(ctx, userRoleKey, userCtx.Role)

			reqID := middleware.GetRequestID(ctx)
			if reqID == "" {
				reqID = c.Get(middleware.HeaderXRequestID)
				if reqID == "" {
					reqID = c.Get(middleware.HeaderXCorrelationID)
				}
				if reqID == "" {
					reqID = uuid.Must(uuid.NewV7()).String()
				}
				ctx = logger.WithRequestID(ctx, reqID)
				ctx = logger.WithCorrelationID(ctx, reqID)
			}
			c.SetUserContext(ctx)
		} else {
			appErr := appErrors.Unauthorized("invalid admin API key")
			gqlErr := pkgGraphQL.FormatError(ctx, appErr)
			return c.Status(http.StatusUnauthorized).JSON(pkgGraphQL.GraphQLErrorResponse{
				Errors: []pkgGraphQL.GraphQLError{gqlErr},
			})
		}
	} else {
		authHeader := c.Get("Authorization")
		secret := "gocart-secret-key-change-in-production"
		if h.cfg != nil && h.cfg.JWT.Secret != "" {
			secret = h.cfg.JWT.Secret
		}

		if authHeader != "" {
			trimmed := strings.TrimSpace(authHeader)
			if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") {
				authHeader = "Bearer " + strings.TrimSpace(trimmed[7:])
			} else if strings.Count(trimmed, ".") == 2 {
				authHeader = "Bearer " + trimmed
			}
			userCtx, err := auth.ValidateToken(authHeader, secret)
			if err != nil {
				logger.FromContext(ctx).Warn("JWT validation failed", "error", err.Error())
			} else if userCtx != nil {
				ctx = auth.WithUser(ctx, userCtx)
				ctx = context.WithValue(ctx, userIDKey, userCtx.UserID)
				ctx = context.WithValue(ctx, userRoleKey, userCtx.Role)
				c.SetUserContext(ctx)
			}
		} else if userCtx, ok := auth.FromContext(ctx); ok && userCtx != nil {
			ctx = context.WithValue(ctx, userIDKey, userCtx.UserID)
			ctx = context.WithValue(ctx, userRoleKey, userCtx.Role)
			c.SetUserContext(ctx)
		} else {
			if legacyID, ok := ctx.Value(userIDKey).(string); ok && legacyID != "" {
				legacyRole, _ := ctx.Value(userRoleKey).(string)
				userCtx := &auth.UserContext{
					UserID: legacyID,
					Role:   legacyRole,
				}
				ctx = auth.WithUser(ctx, userCtx)
				c.SetUserContext(ctx)
			}
		}
	}

	if h.cfg != nil && !h.cfg.GraphQLIntrospectionEnabled && !strings.HasPrefix(c.Get("Content-Type"), "multipart/form-data") {
		body := string(c.Body())
		if strings.Contains(body, "__schema") || strings.Contains(body, "__type") {
			appErr := appErrors.Forbidden("GraphQL introspection is disabled")
			gqlErr := pkgGraphQL.FormatError(ctx, appErr)
			return c.Status(http.StatusOK).JSON(pkgGraphQL.GraphQLErrorResponse{
				Errors: []pkgGraphQL.GraphQLError{gqlErr},
			})
		}
	}

	rawBody := c.Body()
	return adaptor.HTTPHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(ctx)
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") && len(rawBody) > 0 {
			ct, bodyBytes := normalizeGraphQLMultipart(r.Header.Get("Content-Type"), rawBody)
			r.Header.Set("Content-Type", ct)
			r.ContentLength = int64(len(bodyBytes))
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}
		h.server.ServeHTTP(w, r)
	}))(c)
}

type multipartPartData struct {
	name        string
	filename    string
	contentType string
	data        []byte
}

// normalizeGraphQLMultipart ensures "operations" and "map" appear before file parts,
// as required by gqlgen's multipart parser regardless of client field order.
func normalizeGraphQLMultipart(contentType string, rawBody []byte) (string, []byte) {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || params["boundary"] == "" {
		return contentType, rawBody
	}

	mr := multipart.NewReader(bytes.NewReader(rawBody), params["boundary"])
	var opsPart, mapPart *multipartPartData
	var otherParts []multipartPartData
	var order []string

	for {
		p, err := mr.NextPart()
		if err != nil {
			if err == io.EOF {
				break
			}
			return contentType, rawBody
		}
		data, err := io.ReadAll(p)
		_ = p.Close()
		if err != nil {
			return contentType, rawBody
		}

		part := multipartPartData{
			name:        p.FormName(),
			filename:    p.FileName(),
			contentType: p.Header.Get("Content-Type"),
			data:        data,
		}
		order = append(order, part.name)
		switch part.name {
		case "operations":
			opsPart = &part
		case "map":
			mapPart = &part
		default:
			otherParts = append(otherParts, part)
		}
	}

	if opsPart == nil {
		return contentType, rawBody
	}
	if len(order) >= 1 && order[0] == "operations" && (mapPart == nil || (len(order) >= 2 && order[1] == "map")) {
		return contentType, rawBody
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	ordered := make([]multipartPartData, 0, len(order))
	ordered = append(ordered, *opsPart)
	if mapPart != nil {
		ordered = append(ordered, *mapPart)
	}
	ordered = append(ordered, otherParts...)

	for _, part := range ordered {
		var hdr textproto.MIMEHeader
		if part.filename != "" {
			hdr = make(textproto.MIMEHeader)
			hdr.Set("Content-Disposition", `form-data; name="`+escapeQuotes(part.name)+`"; filename="`+escapeQuotes(part.filename)+`"`)
			if part.contentType != "" {
				hdr.Set("Content-Type", part.contentType)
			} else {
				hdr.Set("Content-Type", "application/octet-stream")
			}
			w, err := mw.CreatePart(hdr)
			if err != nil {
				return contentType, rawBody
			}
			if _, err := w.Write(part.data); err != nil {
				return contentType, rawBody
			}
		} else {
			if err := mw.WriteField(part.name, string(part.data)); err != nil {
				return contentType, rawBody
			}
		}
	}

	if err := mw.Close(); err != nil {
		return contentType, rawBody
	}
	return mw.FormDataContentType(), buf.Bytes()
}

func escapeQuotes(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func (h *Handler) HandlePlayground(c *fiber.Ctx) error {
	if h.cfg != nil && !h.cfg.GraphQLIntrospectionEnabled {
		return c.Status(http.StatusForbidden).SendString("GraphQL Introspection/Playground is disabled")
	}
	return adaptor.HTTPHandler(playground.Handler("GoCart API Gateway GraphQL", "/query"))(c)
}

func (h *Handler) RegisterRoutes(app *fiber.App) {
	app.Post("/query", h.HandleQuery)
	app.Get("/query", h.HandlePlayground)
	app.Options("/query", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusNoContent)
	})

	app.Post("/graphql", h.HandleQuery)
	app.Get("/graphql", h.HandlePlayground)
	app.Options("/graphql", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusNoContent)
	})

	app.Get("/playground", h.HandlePlayground)
	app.Options("/playground", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusNoContent)
	})
}
