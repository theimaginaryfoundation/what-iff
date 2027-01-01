package datastore

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/safetyviolationevent"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/utils"
	"go.uber.org/zap"
)

type AdminListSafetyViolationEventsFilters struct {
	Provider *string
	Search   *string
}

func toSafetyViolationEventModel(e *ent.SafetyViolationEvent, fallbackUserID *uuid.UUID) *models.SafetyViolationEvent {
	if e == nil {
		return nil
	}
	m := &models.SafetyViolationEvent{
		ID:              e.ID,
		OccurredAt:      e.OccurredAt,
		Provider:        models.SafetyViolationProvider(e.Provider),
		ViolationType:   "",
		ProviderCode:    "",
		ProviderMessage: e.ProviderMessage,
		RawError:        e.RawError,
		UserID:          uuid.Nil,
		ChatName:        e.ChatName,
		ChatMessageText: e.ChatMessageText,
		CreatedAt:       e.CreatedAt,
		UpdatedAt:       e.UpdatedAt,
	}
	if e.ViolationType != nil {
		m.ViolationType = *e.ViolationType
	}
	if e.ProviderCode != nil {
		m.ProviderCode = *e.ProviderCode
	}
	if fallbackUserID != nil {
		m.UserID = *fallbackUserID
	} else if e.Edges.User != nil {
		m.UserID = e.Edges.User.ID
	}
	if e.ChatID != nil {
		id := *e.ChatID
		m.ChatID = &id
	}
	if e.ChatMessageID != nil {
		id := *e.ChatMessageID
		m.ChatMessageID = &id
	}
	return m
}

func (d *Datastore) CreateSafetyViolationEvent(ctx context.Context, input models.CreateSafetyViolationEventInput) (*models.SafetyViolationEvent, error) {
	occurredAt := input.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}

	entEvent, err := inTxResult(ctx, d, func(tx *ent.Tx) (*ent.SafetyViolationEvent, error) {
		create := tx.SafetyViolationEvent.Create().
			SetOccurredAt(occurredAt).
			SetProvider(safetyviolationevent.Provider(input.Provider)).
			SetProviderMessage(input.ProviderMessage).
			SetRawError(input.RawError).
			SetUserID(input.UserID).
			SetChatName(input.ChatName).
			SetChatMessageText(input.ChatMessageText).
			SetNillableChatID(input.ChatID).
			SetNillableChatMessageID(input.ChatMessageID)
		if violationType := strings.TrimSpace(input.ViolationType); violationType != "" {
			create.SetViolationType(violationType)
		}
		if code := strings.TrimSpace(input.ProviderCode); code != "" {
			create.SetProviderCode(code)
		}
		event, err := create.Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("create.failed", "Entity", "safety violation event"), zap.Error(err))
		}
		return event, err
	})
	if err != nil {
		return nil, err
	}
	return toSafetyViolationEventModel(entEvent, &input.UserID), nil
}

func (d *Datastore) AdminListSafetyViolationEvents(ctx context.Context, pageNum, pageSize int, filters AdminListSafetyViolationEventsFilters) (*models.PaginatedResponse, error) {
	pagination := utils.NormalizePagination(pageNum, pageSize)
	totalCount := 0
	entEvents, err := inTxResult(ctx, d, func(tx *ent.Tx) ([]*ent.SafetyViolationEvent, error) {
		query := tx.SafetyViolationEvent.Query().Where(safetyViolationFilters(filters)...)
		var err error
		if totalCount, err = query.Count(ctx); err != nil {
			d.logger.Error(i18n.T1("count.failed", "Entity", "safety violation events"), zap.Error(err))
			return nil, err
		}
		events, err := query.
			WithUser().
			Offset(pagination.Offset).
			Limit(pagination.PageSize).
			Order(ent.Desc(safetyviolationevent.FieldOccurredAt)).
			All(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "safety violation events"), zap.Error(err))
		}
		return events, err
	})
	if err != nil {
		return nil, err
	}

	results := make([]any, len(entEvents))
	for i, ev := range entEvents {
		results[i] = toSafetyViolationEventModel(ev, nil)
	}
	return utils.BuildPaginatedResponse(results, totalCount, pagination), nil
}

// safetyViolationFilters is the admin list's filters as predicates; a blank filter is no filter.
func safetyViolationFilters(filters AdminListSafetyViolationEventsFilters) []predicate.SafetyViolationEvent {
	var where []predicate.SafetyViolationEvent
	if filters.Provider != nil && strings.TrimSpace(*filters.Provider) != "" {
		where = append(where, safetyviolationevent.ProviderEQ(safetyviolationevent.Provider(strings.TrimSpace(*filters.Provider))))
	}
	if filters.Search != nil && strings.TrimSpace(*filters.Search) != "" {
		search := strings.TrimSpace(*filters.Search)
		where = append(where, safetyviolationevent.Or(
			safetyviolationevent.ProviderMessageContainsFold(search),
			safetyviolationevent.RawErrorContainsFold(search),
			safetyviolationevent.ChatNameContainsFold(search),
			safetyviolationevent.ChatMessageTextContainsFold(search),
		))
	}
	return where
}

func (d *Datastore) AdminGetSafetyViolationEvent(ctx context.Context, id uuid.UUID) (*models.SafetyViolationEvent, error) {
	event, err := d.dbClient.SafetyViolationEvent.Query().
		Where(safetyviolationevent.ID(id)).
		WithUser().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSafetyViolationEventNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "safety violation event"), zap.Error(err))
		return nil, err
	}
	return toSafetyViolationEventModel(event, nil), nil
}
