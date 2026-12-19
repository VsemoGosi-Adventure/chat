-- name: GetChatByEventID :one
SELECT id, event_id, is_active, last_message_at, created_at, updated_at
FROM chat.event_chats
WHERE event_id = $1
LIMIT 1;

-- name: CreateChat :one
INSERT INTO chat.event_chats (event_id, is_active)
VALUES ($1, $2)
ON CONFLICT (event_id) DO UPDATE SET event_id = EXCLUDED.event_id
RETURNING id, event_id, is_active, last_message_at, created_at, updated_at;

-- name: UpdateChatLastMessageAt :exec
UPDATE chat.event_chats
SET last_message_at = $2, updated_at = NOW()
WHERE id = $1;

-- name: LockChatActivity :one
SELECT is_active FROM chat.event_chats WHERE id = $1 FOR UPDATE;

-- name: ArchiveEventChat :exec
INSERT INTO chat.event_chats (event_id, is_active)
VALUES ($1, FALSE)
ON CONFLICT (event_id) DO UPDATE SET is_active = FALSE, updated_at = NOW()
WHERE chat.event_chats.is_active;
