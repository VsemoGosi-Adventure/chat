-- +goose Up
CREATE TABLE chat.notification_outbox (
    request_id UUID PRIMARY KEY,
    recipient_id UUID NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE chat.notification_outbox;
