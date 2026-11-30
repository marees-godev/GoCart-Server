package routes

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	notificationpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/notification"
	gatewayGRPC "github.com/marees-godev/GoCart-Server/gateway/api-gateway/internal/grpc"
	"github.com/marees-godev/GoCart-Server/gateway/api-gateway/static"
)

func RegisterNotificationRoutes(app *fiber.App, grpcClients *gatewayGRPC.Clients) {
	app.Get("/unsubscribe", func(c *fiber.Ctx) error {
		token := strings.TrimSpace(c.Query("token"))
		if token == "" {
			html := strings.Replace(static.UnsubscribeSuccessHTML, "{{.Title}}", "Invalid Link", 1)
			html = strings.Replace(html, "{{.Message}}", "Missing or invalid unsubscribe token.", 1)
			c.Set("Content-Type", "text/html")
			return c.Status(fiber.StatusBadRequest).SendString(html)
		}
		if grpcClients == nil || grpcClients.NotificationClient == nil {
			return c.Status(fiber.StatusServiceUnavailable).SendString("Notification service is unavailable.")
		}

		resp, err := grpcClients.NotificationClient.UnsubscribeNewsletter(c.Context(), &notificationpb.UnsubscribeNewsletterRequest{
			Token: token,
		})
		if err != nil {
			title := "Invalid Link"
			msg := "This unsubscribe link is invalid or has expired."
			if strings.Contains(strings.ToLower(err.Error()), "already") {
				title = "Already Unsubscribed"
				msg = "You are already unsubscribed from the GoCart VIP Club."
			}
			html := strings.Replace(static.UnsubscribeSuccessHTML, "{{.Title}}", title, 1)
			html = strings.Replace(html, "{{.Message}}", msg, 1)
			c.Set("Content-Type", "text/html")
			return c.SendString(html)
		}

		title := "Unsubscribed Successfully"
		if strings.Contains(strings.ToLower(resp.GetMessage()), "already") {
			title = "Already Unsubscribed"
		}
		html := strings.Replace(static.UnsubscribeSuccessHTML, "{{.Title}}", title, 1)
		html = strings.Replace(html, "{{.Message}}", resp.GetMessage(), 1)
		c.Set("Content-Type", "text/html")
		return c.SendString(html)
	})

	app.Post("/unsubscribe", func(c *fiber.Ctx) error {
		token := strings.TrimSpace(c.Query("token"))
		if token == "" {
			token = strings.TrimSpace(c.FormValue("token"))
		}
		if token == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"success": false,
				"error":   "Missing unsubscribe token",
			})
		}
		if grpcClients == nil || grpcClients.NotificationClient == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"success": false,
				"error":   "Notification service is unavailable",
			})
		}

		resp, err := grpcClients.NotificationClient.UnsubscribeNewsletter(c.Context(), &notificationpb.UnsubscribeNewsletterRequest{
			Token: token,
		})
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"success": false,
				"error":   err.Error(),
			})
		}

		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"success": resp.GetSuccess(),
			"message": resp.GetMessage(),
		})
	})
}
