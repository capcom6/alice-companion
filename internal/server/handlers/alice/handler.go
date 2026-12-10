package alice

import (
	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/capcom6/alice-companion/internal/server/auth"
	"github.com/go-core-fx/fiberfx/handler"
	"github.com/go-core-fx/fiberfx/validation"
	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// Handler serves the Alice Dialogs webhook endpoint. The route is authenticated
// by owner decision: an intentionally unauthenticated mode is NOT implemented,
// and any future change to that decision belongs in this comment.
type Handler struct {
	handler.Base

	secret string
	chat   *chat.Service

	logger *zap.Logger
}

// New creates a new Alice webhook HTTP handler.
func New(
	cfg alice.Config,
	chatService *chat.Service,
	validator *validator.Validate,
	logger *zap.Logger,
) handler.Handler {
	return &Handler{
		Base: handler.Base{
			Validator: validator,
		},

		secret: cfg.SharedSecret,
		chat:   chatService,

		logger: logger,
	}
}

// Register registers the Alice webhook route on the version 1 router.
func (h *Handler) Register(r fiber.Router) {
	r.Post(
		"/alice/webhook",
		auth.New(h.secret),
		validation.DecorateWithBodyEx(h.Validator, h.handle),
	)
}

//	@Summary		Handle Alice Dialogs request
//	@Description	Accepts an Alice Dialogs request and answers with a persona dialog shaped for Yandex TTS. Authorized repeat turns use the LLM under a per-request wall-clock deadline and fall back instantly on outage. Anonymous and new sessions get greeting or echo only. Every request must carry the shared secret. The route performs no memory or IoT access.
//	@Tags			alice
//	@Accept			json
//	@Produce		json
//	@Param			key		query		string					true	"Shared secret from ALICE__SHARED_SECRET"
//	@Param			request	body		alice.WebhookRequest	true	"Alice Dialogs request"
//	@Success		200		{object}	alice.Response
//	@Failure		400		{object}	fiberfx.ErrorResponse
//	@Failure		401		{object}	fiberfx.ErrorResponse
//	@Router			/alice/webhook [post]
//
// handle delegates the whole turn to the chat service, which owns fallback
// selection and timing. The route's DecorateWithBodyEx decorator parses and
// validates the body before this runs; authentication runs in the keyauth
// middleware registered first on this route.
func (h *Handler) handle(c fiber.Ctx, req *alice.WebhookRequest) error {
	return c.JSON(h.chat.Reply(c.Context(), req))
}
