package datastore

import (
	"context"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/personalitygenflow"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// toFlowModel converts an Ent PersonalityGenFlow to the API model.
func toFlowModel(e *ent.PersonalityGenFlow) *models.PersonalityGenFlow {
	if e == nil {
		return nil
	}

	m := &models.PersonalityGenFlow{
		ID:               e.ID,
		Status:           string(e.Status),
		CurrentStep:      e.CurrentStep,
		Answers:          e.Answers,
		GeneratedPrompt:  e.GeneratedPrompt,
		GeneratedAboutMe: e.GeneratedAboutMe,
		GeneratedNames:   e.GeneratedNames,
		ImageStyle:       e.ImageStyle,
		CreatedAt:        e.CreatedAt,
		UpdatedAt:        e.UpdatedAt,
	}

	if e.Edges.Personality != nil {
		pid := e.Edges.Personality.ID
		m.PersonalityID = &pid
	}

	if e.Edges.ReferenceImage != nil {
		refID := e.Edges.ReferenceImage.ID
		m.ReferenceImageID = &refID
		m.ReferenceImageURL = personalityExpressionImageURL(&refID)
	}

	return m
}

// GetOrCreateActiveFlow returns the most recently updated active flow (in_progress/generated), or creates one.
func (d *Datastore) GetOrCreateActiveFlow(ctx context.Context, userID uuid.UUID) (*models.PersonalityGenFlow, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PersonalityGenFlow, error) {
		existing, err := tx.PersonalityGenFlow.Query().
			Where(flowOpen(), personalitygenflow.HasUserWith(user.ID(userID))).
			WithPersonality().
			WithReferenceImage().
			Order(ent.Desc(personalitygenflow.FieldUpdatedAt)).
			First(ctx)
		if err == nil {
			return toFlowModel(existing), nil
		}
		if !ent.IsNotFound(err) {
			d.logger.Error(i18n.T1("query.failed", "Entity", "active gen flow"), zap.Error(err))
			return nil, err
		}
		return d.createFlowTx(ctx, tx, userID)
	})
}

// createFlowTx starts an empty flow for the user.
func (d *Datastore) createFlowTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID) (*models.PersonalityGenFlow, error) {
	created, err := tx.PersonalityGenFlow.Create().SetUserID(userID).Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("create.failed", "Entity", "gen flow"), zap.Error(err))
		return nil, err
	}
	return toFlowModel(created), nil
}

// flowOpen matches a flow that has not been accepted: still being answered, or with a draft.
func flowOpen() predicate.PersonalityGenFlow {
	return personalitygenflow.StatusIn(personalitygenflow.StatusInProgress, personalitygenflow.StatusGenerated)
}

// ownedFlow matches the flow when it is the user's.
func ownedFlow(userID, flowID uuid.UUID) predicate.PersonalityGenFlow {
	return personalitygenflow.And(personalitygenflow.ID(flowID), personalitygenflow.HasUserWith(user.ID(userID)))
}

// ensureFlowTx returns ErrFlowNotFound unless a flow matches where.
func (d *Datastore) ensureFlowTx(ctx context.Context, tx *ent.Tx, where ...predicate.PersonalityGenFlow) error {
	exists, err := tx.PersonalityGenFlow.Query().Where(where...).Exist(ctx)
	if err != nil {
		d.logger.Error(i18n.T("personality.flow.ownership_check_failed"), zap.Error(err))
		return err
	}
	if !exists {
		return ErrFlowNotFound
	}
	return nil
}

// GetFlow returns a specific flow by ID, scoped to the user.
func (d *Datastore) GetFlow(ctx context.Context, userID, flowID uuid.UUID) (*models.PersonalityGenFlow, error) {
	flow, err := d.dbClient.PersonalityGenFlow.Query().
		Where(ownedFlow(userID, flowID)).
		WithPersonality().
		WithReferenceImage().
		Only(ctx)

	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrFlowNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "gen flow"), zap.Error(err))
		return nil, err
	}

	return toFlowModel(flow), nil
}

// UpdateFlow saves partial wizard progress (answers + current_step).
func (d *Datastore) UpdateFlow(ctx context.Context, userID uuid.UUID, flowID uuid.UUID, req models.UpdateFlowRequest) (*models.PersonalityGenFlow, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PersonalityGenFlow, error) {
		// Fetch the current flow (also verifies ownership).
		current, err := tx.PersonalityGenFlow.Query().
			Where(ownedFlow(userID, flowID)).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, ErrFlowNotFound
			}
			d.logger.Error(i18n.T("personality.flow.update_query_failed"), zap.Error(err))
			return nil, err
		}

		if req.ReferenceImageID != nil {
			if err := ensureUserOwnsImage(ctx, tx, userID, *req.ReferenceImageID); err != nil {
				return nil, err
			}
		}

		mutation := tx.PersonalityGenFlow.UpdateOneID(flowID).
			SetCurrentStep(req.CurrentStep).
			SetAnswers(req.Answers).
			SetImageStyle(req.ImageStyle)

		if req.ReferenceImageID != nil {
			mutation = mutation.SetReferenceImageID(*req.ReferenceImageID)
		} else {
			mutation = mutation.ClearReferenceImage()
		}

		// If the flow was already generated, editing answers invalidates that — reset to in_progress.
		if current.Status == personalitygenflow.StatusGenerated {
			mutation = mutation.
				SetStatus(personalitygenflow.StatusInProgress).
				SetGeneratedPrompt("").
				SetGeneratedAboutMe("").
				SetGeneratedNames([]string{})
		}

		_, err = mutation.Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("update.failed", "Entity", "gen flow"), zap.Error(err))
			return nil, err
		}

		// Reload with edges — ent's UpdateOneID.Save returns only the bare row
		// without any eager-loaded edges. We need WithReferenceImage and
		// WithPersonality in the response model, so a second read is required.
		updated, err := tx.PersonalityGenFlow.Query().
			Where(personalitygenflow.ID(flowID)).
			WithPersonality().
			WithReferenceImage().
			Only(ctx)
		if err != nil {
			d.logger.Error(i18n.T1("query.failed", "Entity", "gen flow after update"), zap.Error(err))
			return nil, err
		}

		return toFlowModel(updated), nil
	})
}

// ResetFlow archives the given flow and creates a fresh in_progress flow.
func (d *Datastore) ResetFlow(ctx context.Context, userID, flowID uuid.UUID) (*models.PersonalityGenFlow, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PersonalityGenFlow, error) {
		if err := d.ensureFlowTx(ctx, tx, ownedFlow(userID, flowID)); err != nil {
			return nil, err
		}

		activeGenerationJobExists, err := tx.Job.Query().
			Where(
				job.HasOwnerWith(user.ID(userID)),
				job.JobTypeEQ("personality_generation"),
				job.ReferenceEQ(flowID.String()),
				livePersonalityJob(),
			).
			Exist(ctx)
		if err != nil {
			d.logger.Error("personality flow reset: active generation job lookup failed", zap.Error(err))
			return nil, err
		}
		if activeGenerationJobExists {
			return nil, ErrFlowGenerationJobAlreadyActive
		}

		_, err = tx.PersonalityGenFlow.UpdateOneID(flowID).
			SetStatus(personalitygenflow.StatusAccepted).
			SetCurrentStep(0).
			SetAnswers(map[string]string{}).
			SetGeneratedPrompt("").
			SetGeneratedAboutMe("").
			SetGeneratedNames([]string{}).
			SetImageStyle("auto").
			ClearReferenceImage().
			ClearPersonality().
			Save(ctx)
		if err != nil {
			d.logger.Error(i18n.T("personality.flow.reset_failed"), zap.Error(err))
			return nil, err
		}

		return d.createFlowTx(ctx, tx, userID)
	})
}

// SetFlowGenerated stores the generated personality and marks the flow "generated". It replaces the
// draft of a flow that already has one (a regenerate) and refuses an accepted flow.
func (d *Datastore) SetFlowGenerated(ctx context.Context, userID, flowID uuid.UUID, prompt, aboutMe string, names []string) (*models.PersonalityGenFlow, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PersonalityGenFlow, error) {
		if err := d.ensureFlowTx(ctx, tx, ownedFlow(userID, flowID), flowOpen()); err != nil {
			return nil, err
		}

		// The status is checked again by the update itself: the draft can be accepted meanwhile.
		updated, err := tx.PersonalityGenFlow.UpdateOneID(flowID).
			Where(flowOpen()).
			SetStatus(personalitygenflow.StatusGenerated).
			SetGeneratedPrompt(prompt).
			SetGeneratedAboutMe(aboutMe).
			SetGeneratedNames(names).
			Save(ctx)
		if ent.IsNotFound(err) {
			return nil, ErrFlowNotFound
		}
		if err != nil {
			d.logger.Error(i18n.T("personality.flow.set_generated_failed"), zap.Error(err))
			return nil, err
		}

		return toFlowModel(updated), nil
	})
}

// AcceptFlow links the flow to a created personality and marks it as accepted. A flow is accepted
// once: ErrFlowAlreadyAccepted when another request did so first, whose personality it keeps.
func (d *Datastore) AcceptFlow(ctx context.Context, userID, flowID, personalityID uuid.UUID) (*models.PersonalityGenFlow, error) {
	return inTxResult(ctx, d, func(tx *ent.Tx) (*models.PersonalityGenFlow, error) {
		if err := d.ensureFlowTx(ctx, tx, ownedFlow(userID, flowID)); err != nil {
			return nil, err
		}

		updated, err := tx.PersonalityGenFlow.UpdateOneID(flowID).
			Where(personalitygenflow.StatusNEQ(personalitygenflow.StatusAccepted)).
			SetStatus(personalitygenflow.StatusAccepted).
			SetPersonalityID(personalityID).
			Save(ctx)
		if ent.IsNotFound(err) {
			return nil, ErrFlowAlreadyAccepted
		}
		if err != nil {
			d.logger.Error(i18n.T("personality.flow.accept_failed"), zap.Error(err))
			return nil, err
		}

		return toFlowModel(updated), nil
	})
}
