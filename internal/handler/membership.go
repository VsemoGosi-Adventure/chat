package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/VsemoGosi-Adventure/chat/internal/middleware"
	"github.com/VsemoGosi-Adventure/chat/internal/service"
	"github.com/google/uuid"
)

var errNotMember = errors.New("chat requires an active event membership")

type Membership struct {
	Events   string
	Personal string
	HTTP     *http.Client
}

func (m Membership) ChatDeadline(ctx context.Context, eventID, userID uuid.UUID) (time.Time, error) {
	var event struct {
		Status   string    `json:"status"`
		StartsAt time.Time `json:"starts_at"`
		EndsAt   time.Time `json:"ends_at"`
	}
	if err := m.read(ctx, strings.TrimRight(m.Events, "/")+"/api/events/"+eventID.String(), userID, &event); err != nil {
		return time.Time{}, err
	}
	if event.EndsAt.IsZero() {
		event.EndsAt = event.StartsAt.Add(12 * time.Hour)
	}
	if event.Status != "active" || !event.EndsAt.After(time.Now()) {
		return time.Time{}, service.ErrChatArchived
	}
	return event.EndsAt, nil
}

func (m Membership) Members(ctx context.Context, eventID, userID uuid.UUID) ([]uuid.UUID, error) {
	var rows []struct {
		UserID uuid.UUID `json:"user_id"`
	}
	err := m.read(ctx, strings.TrimRight(m.Events, "/")+"/api/events/"+eventID.String()+"/participants", userID, &rows)
	if err != nil {
		return nil, err
	}
	members := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		members = append(members, row.UserID)
	}
	return members, nil
}

func (m Membership) Username(ctx context.Context, userID uuid.UUID) (string, error) {
	var row struct {
		Username string `json:"username"`
	}
	err := m.read(ctx, strings.TrimRight(m.Personal, "/")+"/v1/profile", userID, &row)
	if err != nil {
		return "", err
	}
	if row.Username == "" {
		return "", errors.New("empty profile username")
	}
	return row.Username, nil
}

func (m Membership) read(ctx context.Context, url string, userID uuid.UUID, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-User-ID", userID.String())
	response, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound {
		return errNotMember
	}
	if response.StatusCode != http.StatusOK {
		return errors.New("membership dependency unavailable")
	}
	return json.NewDecoder(response.Body).Decode(result)
}

func (m Membership) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eventID, err := uuid.Parse(r.PathValue("event_id"))
		if err != nil {
			http.Error(w, "Invalid event_id", http.StatusBadRequest)
			return
		}
		user, ok := middleware.GetUserID(r.Context())
		if !ok {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if _, err := m.Members(r.Context(), eventID, user); err != nil {
			if errors.Is(err, errNotMember) {
				http.Error(w, "Forbidden", http.StatusForbidden)
			} else {
				http.Error(w, "Membership service unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}
