package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/VsemoGosi-Adventure/chat/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PublishNotification func(context.Context, string, []byte) error

func enqueueChatNotifications(ctx context.Context, tx pgx.Tx, eventID uuid.UUID, message *domain.Message, members []uuid.UUID) error {
	body := []rune(message.Body)
	if len(body) > 500 {
		body = body[:500]
	}
	for _, recipient := range members {
		if recipient == message.UserID {
			continue
		}
		requestID := uuid.New()
		payload, err := json.Marshal(map[string]any{
			"schema_version": 1, "request_id": requestID, "recipient_user_id": recipient,
			"source": "chat", "type": "chat_message", "occurred_at": message.CreatedAt,
			"title": "Новое сообщение во встрече", "body": string(body),
			"payload": map[string]uuid.UUID{"event_id": eventID, "message_id": message.ID},
		})
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO chat.notification_outbox (request_id, recipient_id, payload) VALUES ($1, $2, $3)",
			requestID, recipient, payload)
		if err != nil {
			return err
		}
	}
	return nil
}

// DrainNotification publishes one message before deleting it. A retry sends the same request ID.
func DrainNotification(ctx context.Context, pool *pgxpool.Pool, publish PublishNotification) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var requestID, recipient uuid.UUID
	var payload []byte
	err = tx.QueryRow(ctx, `SELECT request_id, recipient_id, payload FROM chat.notification_outbox
		ORDER BY created_at, request_id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&requestID, &recipient, &payload)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := publish(ctx, recipient.String(), payload); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM chat.notification_outbox WHERE request_id = $1", requestID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
