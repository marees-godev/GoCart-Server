package handler

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/marees-godev/GoCart-Server/pkg/auth"
	appErrors "github.com/marees-godev/GoCart-Server/pkg/errors"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/dto"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/middleware"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/model"
	"github.com/marees-godev/GoCart-Server/services/delivery-service/internal/service"
)

type DeliveryHandler struct {
	deliveryService service.DeliveryService
	jwtSecret       string
}

func NewDeliveryHandler(deliveryService service.DeliveryService, jwtSecret ...string) *DeliveryHandler {
	secret := ""
	if len(jwtSecret) > 0 {
		secret = jwtSecret[0]
	}
	return &DeliveryHandler{
		deliveryService: deliveryService,
		jwtSecret:       secret,
	}
}

func (h *DeliveryHandler) RegisterRoutes(app *fiber.App) {
	app.Get("/orders/:orderId/tracking", h.GetTrackingByOrderID)
	app.Get("/orders/:orderId/tracking/history", h.GetTrackingHistory)
	app.Get("/orders/:orderId/estimate", h.EstimateDelivery)
	app.Get("/api/deliveries/estimate/:orderId", h.EstimateDelivery)
	app.Get("/deliveries/:id/history", h.GetTrackingHistory)
	app.Get("/deliveries/:trackingNumber", h.GetTrackingByNumber)
	app.Patch("/deliveries/:id/status", h.UpdateStatus)
	app.Post("/webhooks/delivery", h.HandleWebhook)
	app.Post("/api/webhooks/delivery", h.HandleWebhook)

	// Partner Profile Management
	partnerAuth := middleware.DeliveryPartnerAuthMiddleware(h.jwtSecret)

	app.Get("/api/partners/me", partnerAuth, h.GetMyProfile)
	app.Put("/api/partners/me", partnerAuth, h.UpdateMyProfile)
}

func (h *DeliveryHandler) GetTrackingByOrderID(c *fiber.Ctx) error {
	orderID := strings.TrimSpace(c.Params("orderId"))
	if orderID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "order_id is required",
			},
		})
	}

	delivery, err := h.deliveryService.GetDeliveryByOrderID(c.UserContext(), orderID)
	if err != nil {
		return h.handleError(c, err)
	}
	if authResp, ok := h.authorizeDeliveryHTTP(c, delivery); !ok {
		return authResp
	}

	return c.Status(fiber.StatusOK).JSON(dto.FromDelivery(delivery))
}

func (h *DeliveryHandler) GetTrackingByNumber(c *fiber.Ctx) error {
	trackingNumber := strings.TrimSpace(c.Params("trackingNumber"))
	if trackingNumber == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "tracking_number is required",
			},
		})
	}

	delivery, err := h.deliveryService.GetDeliveryByTrackingNumber(c.UserContext(), trackingNumber)
	if err != nil {
		return h.handleError(c, err)
	}
	if authResp, ok := h.authorizeDeliveryHTTP(c, delivery); !ok {
		return authResp
	}

	return c.Status(fiber.StatusOK).JSON(dto.FromDelivery(delivery))
}

func (h *DeliveryHandler) GetTrackingHistory(c *fiber.Ctx) error {
	deliveryID := strings.TrimSpace(c.Params("id"))
	orderID := strings.TrimSpace(c.Params("orderId"))
	trackingNumber := strings.TrimSpace(c.Query("tracking_number"))

	delivery, updates, err := h.deliveryService.GetTrackingHistory(c.UserContext(), deliveryID, orderID, trackingNumber)
	if err != nil {
		return h.handleError(c, err)
	}
	if authResp, ok := h.authorizeDeliveryHTTP(c, delivery); !ok {
		return authResp
	}

	resp := dto.FromDelivery(&model.Delivery{
		ID:              delivery.ID,
		OrderID:         delivery.OrderID,
		TrackingNumber:  delivery.TrackingNumber,
		DeliveryPartner: delivery.DeliveryPartner,
		Status:          delivery.Status,
		TrackingUpdates: updates,
		UpdatedAt:       delivery.UpdatedAt,
	})

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"delivery_id":      delivery.ID,
		"order_id":         delivery.OrderID,
		"tracking_number":  delivery.TrackingNumber,
		"status":           delivery.Status,
		"tracking_updates": resp.TrackingUpdates,
	})
}

func (h *DeliveryHandler) authorizeDeliveryHTTP(c *fiber.Ctx, delivery *model.Delivery) (error, bool) {
	if strings.TrimSpace(h.jwtSecret) == "" {
		return nil, true
	}
	authHeader := strings.TrimSpace(c.Get("Authorization"))
	if authHeader == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnauthorized,
				"message": "authorization header is required",
			},
		}), false
	}
	parts := strings.SplitN(authHeader, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnauthorized,
				"message": "invalid authorization format, expected Bearer <token>",
			},
		}), false
	}
	claims, err := auth.ValidateToken(strings.TrimSpace(parts[1]), h.jwtSecret)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnauthorized,
				"message": "invalid or expired token",
			},
		}), false
	}
	role := strings.ToUpper(strings.TrimSpace(claims.Role))
	if role == "ADMIN" || role == "DELIVERY_PARTNER" {
		return nil, true
	}
	ownerID := strings.TrimSpace(delivery.ShippingAddress.UserID)
	if ownerID == "" || !strings.EqualFold(ownerID, strings.TrimSpace(claims.UserID)) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeForbidden,
				"message": "access denied: cannot access another customer's tracking history",
			},
		}), false
	}
	return nil, true
}

func (h *DeliveryHandler) UpdateStatus(c *fiber.Ctx) error {
	id := strings.TrimSpace(c.Params("id"))
	if id == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "id is required",
			},
		})
	}

	var req dto.UpdateStatusRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "invalid request body",
			},
		})
	}

	targetStatus := model.DeliveryStatus(strings.ToUpper(strings.TrimSpace(string(req.Status))))
	if targetStatus == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "status is required",
			},
		})
	}

	delivery, err := h.deliveryService.ProcessStatusUpdate(c.UserContext(), &dto.DeliveryStatusUpdateRequest{
		DeliveryID:        id,
		Status:            targetStatus,
		EstimatedDelivery: req.EstimatedDelivery,
		ActualDelivery:    req.ActualDelivery,
		Location:          req.Location,
		Notes:             req.Notes,
	})
	if err != nil {
		return h.handleError(c, err)
	}

	resp := fiber.Map{
		"id":               delivery.ID,
		"order_id":         delivery.OrderID,
		"tracking_number":  delivery.TrackingNumber,
		"delivery_partner": delivery.DeliveryPartner,
		"status":           delivery.Status,
		"shipping_address": delivery.ShippingAddress,
		"updated_at":       delivery.UpdatedAt,
	}
	if delivery.EstimatedDelivery != nil {
		resp["estimated_delivery"] = delivery.EstimatedDelivery
	}
	if delivery.ActualDelivery != nil {
		resp["actual_delivery"] = delivery.ActualDelivery
	}

	return c.Status(fiber.StatusOK).JSON(resp)
}

func (h *DeliveryHandler) HandleWebhook(c *fiber.Ctx) error {
	var req dto.DeliveryStatusUpdateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "invalid request body",
			},
		})
	}

	delivery, err := h.deliveryService.ProcessStatusUpdate(c.UserContext(), &req)
	if err != nil {
		return h.handleError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(dto.FromDelivery(delivery))
}

func (h *DeliveryHandler) EstimateDelivery(c *fiber.Ctx) error {
	orderID := strings.TrimSpace(c.Params("orderId"))
	if orderID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "order_id is required",
			},
		})
	}

	partner := strings.TrimSpace(c.Query("partner"))
	estimate, err := h.deliveryService.EstimateDelivery(c.UserContext(), orderID, partner)
	if err != nil {
		return h.handleError(c, err)
	}

	return c.Status(fiber.StatusOK).JSON(estimate)
}

func (h *DeliveryHandler) GetMyProfile(c *fiber.Ctx) error {
	partnerID := middleware.GetPartnerID(c)
	if partnerID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnauthorized,
				"message": "partner_id not found in request context",
			},
		})
	}

	profile, err := h.deliveryService.GetPartnerProfile(c.UserContext(), partnerID)
	if err != nil {
		return h.handleError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(dto.FromPartnerProfile(profile))
}

func (h *DeliveryHandler) UpdateMyProfile(c *fiber.Ctx) error {
	partnerID := middleware.GetPartnerID(c)
	if partnerID == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnauthorized,
				"message": "partner_id not found in request context",
			},
		})
	}

	var req dto.UpdatePartnerProfileRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeBadRequest,
				"message": "invalid request body",
			},
		})
	}

	profile, err := h.deliveryService.UpdatePartnerProfile(c.UserContext(), partnerID, req.CompanyName, req.Email, req.ContactNumber, req.GSTIN)
	if err != nil {
		return h.handleError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(dto.FromPartnerProfile(profile))
}

func (h *DeliveryHandler) handleError(c *fiber.Ctx, err error) error {
	var transitionErr *model.InvalidStateTransitionError
	if errors.As(err, &transitionErr) {
		return c.Status(transitionErr.HTTPStatusCode()).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErrors.CodeUnprocessableEntity,
				"message": transitionErr.Error(),
			},
		})
	}

	appErr := appErrors.AsAppError(err)
	if appErr != nil {
		statusCode := appErr.HTTPStatus
		if statusCode == 0 {
			statusCode = fiber.StatusInternalServerError
		}
		return c.Status(statusCode).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    appErr.Code,
				"message": appErr.Message,
			},
		})
	}

	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
		"error": fiber.Map{
			"code":    appErrors.CodeInternalError,
			"message": err.Error(),
		},
	})
}
