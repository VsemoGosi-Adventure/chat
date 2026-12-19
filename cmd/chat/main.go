package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/VsemoGosi-Adventure/chat/internal/config"
	"github.com/VsemoGosi-Adventure/chat/internal/handler"
	"github.com/VsemoGosi-Adventure/chat/internal/middleware"
	"github.com/VsemoGosi-Adventure/chat/internal/service"
	"github.com/VsemoGosi-Adventure/chat/internal/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/segmentio/kafka-go"

	_ "github.com/VsemoGosi-Adventure/chat/docs"
	httpSwagger "github.com/swaggo/http-swagger"
)

// @title           Chat Service API
// @version         1.0
// @description     Real-time chat service for event participants with WebSocket support
// @termsOfService  http://swagger.io/terms/

// @contact.name   API Support
// @contact.email  support@adventure.com

// @license.name  MIT
// @license.url   https://opensource.org/licenses/MIT

// @host      localhost:8080
// @BasePath  /api/v1

// @securityDefinitions.apikey ApiKeyAuth
// @in header
// @name X-User-ID
// @description User ID passed from API Gateway (Traefik) after authentication

func main() {
	if err := run(); err != nil {
		log.Fatalf("application failed: %v", err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	ctx := context.Background()

	poolCfg, err := pgxpool.ParseConfig(cfg.Database.DSN)
	if err != nil {
		return fmt.Errorf("failed to parse database DSN: %w", err)
	}

	poolCfg.MaxConns = cfg.Database.MaxConns
	poolCfg.MinConns = cfg.Database.MinConns
	poolCfg.MaxConnLifetime = cfg.Database.MaxConnLifetime
	poolCfg.MaxConnIdleTime = cfg.Database.MaxConnIdleTime

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("failed to create connection pool: %w", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("failed to ping database: %w", err)
	}

	log.Println("database connection established")

	chatService := service.NewChatService(pool)

	hub := websocket.NewHub(cfg.WebSocket.BroadcastBuffer)
	hubCtx, hubCancel := context.WithCancel(ctx)
	defer hubCancel()

	go hub.Run(hubCtx)
	if len(cfg.LifecycleBrokers) != 0 {
		reader := kafka.NewReader(kafka.ReaderConfig{
			Brokers: cfg.LifecycleBrokers, Topic: "event.finished", GroupID: "chat-event-lifecycle",
		})
		defer reader.Close()
		go consumeFinishedEvents(hubCtx, reader, chatService)
	}
	if len(cfg.NotificationBrokers) != 0 {
		writer := &kafka.Writer{Addr: kafka.TCP(cfg.NotificationBrokers...), Topic: cfg.NotificationTopic,
			Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll}
		defer writer.Close()
		publish := func(ctx context.Context, key string, payload []byte) error {
			return writer.WriteMessages(ctx, kafka.Message{Key: []byte(key), Value: payload})
		}
		go runNotificationOutbox(hubCtx, pool, publish)
	}

	chatHandler := handler.NewChatHandler(chatService)
	membership := handler.Membership{Events: cfg.EventsURL, Personal: cfg.PersonalURL, HTTP: &http.Client{Timeout: 4 * time.Second}}
	wsHandler := handler.NewWebSocketHandler(hub, chatService, cfg.WebSocket, membership)

	mux := http.NewServeMux()

	mux.Handle("GET /api/v1/chats/{event_id}/messages", middleware.UserContextMiddleware(membership.Require(http.HandlerFunc(chatHandler.GetMessages))))
	mux.Handle("GET /api/v1/chats/{event_id}/ws", middleware.UserContextMiddleware(membership.Require(http.HandlerFunc(wsHandler.HandleWebSocket))))

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	mux.Handle("GET /swagger/", httpSwagger.WrapHandler)

	srv := &http.Server{
		Addr:         ":" + cfg.Server.Port,
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("server listening on %s", srv.Addr)
		serverErrors <- srv.ListenAndServe()
	}()

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErrors:
		return fmt.Errorf("server error: %w", err)
	case sig := <-shutdown:
		log.Printf("received signal %v, starting graceful shutdown", sig)

		hubCancel()

		shutdownCtx, cancel := context.WithTimeout(ctx, cfg.Server.ShutdownTimeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			srv.Close()
			return fmt.Errorf("failed to gracefully shutdown server: %w", err)
		}

		log.Println("server stopped gracefully")
	}

	return nil
}

func runNotificationOutbox(ctx context.Context, pool *pgxpool.Pool, publish service.PublishNotification) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for ctx.Err() == nil {
				hasMore, err := service.DrainNotification(ctx, pool, publish)
				if err != nil {
					log.Printf("notification outbox: %v", err)
					break
				}
				if !hasMore {
					break
				}
			}
		}
	}
}
