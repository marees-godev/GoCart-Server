package routes

import (
	"crypto/subtle"
	"strings"

	"github.com/gofiber/fiber/v2"
	customerpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/customer"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
)

type bolnaWebhookPayload struct {
	ID                string `json:"id"`
	ExecutionID       string `json:"execution_id"`
	Status            string `json:"status"`
	TerminationReason string `json:"termination_reason"`
}

func RegisterCustomerRoutes(app *fiber.App, grpcClients *gatewayGRPC.Clients, webhookSecret string) {
	secret := strings.TrimSpace(webhookSecret)

	app.Post("/webhooks/bolna", func(c *fiber.Ctx) error {
		if !isValidBolnaSecret(c, secret) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "invalid webhook credentials",
			})
		}
		if grpcClients == nil || grpcClients.CustomerClient == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "customer service is unavailable",
			})
		}

		var payload bolnaWebhookPayload
		if err := c.BodyParser(&payload); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid webhook payload",
			})
		}

		callID := strings.TrimSpace(payload.ExecutionID)
		if callID == "" {
			callID = strings.TrimSpace(payload.ID)
		}
		if callID == "" || strings.TrimSpace(payload.Status) == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "call id and status are required",
			})
		}

		resp, err := grpcClients.CustomerClient.ProcessBolnaWebhook(c.Context(), &customerpb.ProcessBolnaWebhookRequest{
			ExternalCallId:    callID,
			Status:            strings.TrimSpace(payload.Status),
			TerminationReason: strings.TrimSpace(payload.TerminationReason),
		})
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "failed to process webhook",
			})
		}

		if resp.GetUnknownCall() {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "callback reference not found yet",
			})
		}

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"received":     true,
			"processed":    resp.GetProcessed(),
			"duplicate":    resp.GetDuplicate(),
			"unknown_call": false,
			"status":       resp.GetStatus(),
		})
	})
}

func isValidBolnaSecret(c *fiber.Ctx, expected string) bool {
	if expected == "" {
		return false
	}
	provided := strings.TrimSpace(c.Get("x-bolna-secret"))
	if len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}
