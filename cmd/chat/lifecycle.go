package main

import (
	"context"
	"log"
	"time"

	"github.com/VsemoGosi-Adventure/chat/internal/service"
	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
)

func consumeFinishedEvents(ctx context.Context, reader *kafka.Reader, chat *service.ChatService) {
	for ctx.Err() == nil {
		message, err := reader.FetchMessage(ctx)
		if err != nil {
			if !waitLifecycleRetry(ctx, err) {
				return
			}
			continue
		}
		eventID, parseErr := uuid.ParseBytes(message.Value)
		if parseErr != nil || eventID == uuid.Nil || string(message.Key) != eventID.String() {
			log.Print("invalid event.finished message")
		} else if !retryLifecycle(ctx, func() error {
			return chat.ArchiveEvent(ctx, eventID)
		}) {
			return
		}
		if !retryLifecycle(ctx, func() error { return reader.CommitMessages(ctx, message) }) {
			return
		}
	}
}

func retryLifecycle(ctx context.Context, run func() error) bool {
	for ctx.Err() == nil {
		err := run()
		if err == nil {
			return true
		}
		if !waitLifecycleRetry(ctx, err) {
			return false
		}
	}
	return false
}

func waitLifecycleRetry(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	log.Printf("chat event lifecycle: %v", err)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(time.Second):
		return true
	}
}
