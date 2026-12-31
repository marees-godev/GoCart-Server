package routes

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/gofiber/fiber/v2"
	paymentpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/payment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func verifyRazorpayWebhookSignature(body []byte, signature, secret string) bool {
	if secret == "" || signature == "" || len(body) == 0 {
		return false
	}
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	expected := hex.EncodeToString(h.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signature))
}

func RegisterPaymentRoutes(app *fiber.App, paymentClient paymentpb.PaymentServiceClient, webhookSecret string) {
	handler := func(c *fiber.Ctx) error {
		body := c.Body()
		signature := strings.TrimSpace(c.Get("X-Razorpay-Signature"))
		if signature == "" {
			signature = strings.TrimSpace(c.Get("x-razorpay-signature"))
		}

		if !verifyRazorpayWebhookSignature(body, signature, webhookSecret) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"status":  "error",
				"message": "invalid razorpay webhook signature",
			})
		}

		if paymentClient == nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status":  "error",
				"message": "payment service client unavailable",
			})
		}

		resp, err := paymentClient.HandleRazorpayWebhook(c.UserContext(), &paymentpb.HandleRazorpayWebhookRequest{
			Payload: body,
		})
		if err != nil {
			st, ok := status.FromError(err)
			if ok {
				switch st.Code() {
				case codes.NotFound:
					return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
						"status":  "error",
						"message": st.Message(),
					})
				case codes.InvalidArgument, codes.FailedPrecondition:
					return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
						"status":  "error",
						"message": st.Message(),
					})
				case codes.Unavailable:
					return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
						"status":  "error",
						"message": st.Message(),
					})
				}
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"status":  "error",
					"message": st.Message(),
				})
			}
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"status":  "error",
				"message": err.Error(),
			})
		}

		msg := "webhook processed successfully"
		if resp != nil && resp.Message != "" {
			msg = resp.Message
		}
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status":  "success",
			"message": msg,
		})
	}

	app.Post("/webhooks/razorpay", handler)
	app.Post("/webhooks/payment", handler)
}
