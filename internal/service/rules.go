package service

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"

	"paysplit/internal/httpx"
	"paysplit/internal/ids"
	"paysplit/internal/model"
	"paysplit/internal/store"
)

type CreateRuleInput struct {
	Name             string   `json:"name"`
	DestinationType  string   `json:"destinationType"`
	DestinationID    string   `json:"destinationId"`
	AllocationMethod string   `json:"allocationMethod"`
	FixedAmount      *int64   `json:"fixedAmount"`
	Percentage       *float64 `json:"percentage"`
	PercentageBPS    *int64   `json:"percentageBps"`
	Priority         int      `json:"priority"`
	Status           string   `json:"status"`
}

type UpdateRuleInput struct {
	Name             string   `json:"name"`
	AllocationMethod string   `json:"allocationMethod"`
	FixedAmount      *int64   `json:"fixedAmount"`
	Percentage       *float64 `json:"percentage"`
	PercentageBPS    *int64   `json:"percentageBps"`
	Priority         int      `json:"priority"`
	Status           string   `json:"status"`
}

func resolvePercentage(pct *float64, bps *int64) (*int64, *httpx.APIError) {
	if pct != nil && bps != nil {
		return nil, httpx.BadRequest("invalid_allocation", "Provide either percentage or percentageBps, not both.")
	}
	if pct != nil {
		if *pct <= 0 || *pct > 100 {
			return nil, httpx.BadRequest("invalid_percentage", "Percentage must be greater than 0 and at most 100.")
		}
		v := int64(math.Round(*pct * 100))
		return &v, nil
	}
	if bps != nil {
		if *bps <= 0 || *bps > 10000 {
			return nil, httpx.BadRequest("invalid_percentage", "percentageBps must be between 1 and 10000.")
		}
		return bps, nil
	}
	return nil, nil
}

func (s *Service) validateRuleAllocation(method string, fixed *int64, pct *float64, bps *int64) (string, *int64, *int64, *httpx.APIError) {
	method = strings.ToLower(strings.TrimSpace(method))
	percentage, apiErr := resolvePercentage(pct, bps)
	if apiErr != nil {
		return "", nil, nil, apiErr
	}
	switch method {
	case model.MethodFixed:
		if fixed == nil || *fixed <= 0 {
			return "", nil, nil, httpx.BadRequest("invalid_amount", "A positive fixedAmount is required for fixed rules.")
		}
		if percentage != nil {
			return "", nil, nil, httpx.BadRequest("invalid_allocation", "Fixed rules cannot include a percentage.")
		}
		return method, fixed, nil, nil
	case model.MethodPercentage:
		if percentage == nil {
			return "", nil, nil, httpx.BadRequest("invalid_allocation", "A percentage is required for percentage rules.")
		}
		if fixed != nil {
			return "", nil, nil, httpx.BadRequest("invalid_allocation", "Percentage rules cannot include a fixed amount.")
		}
		return method, nil, percentage, nil
	default:
		return "", nil, nil, httpx.BadRequest("invalid_allocation_method", "allocationMethod must be fixed or percentage.")
	}
}

func (s *Service) validateRuleStatus(user *model.User, status string) (string, *httpx.APIError) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = model.StatusDraft
	}
	switch status {
	case model.StatusDraft, model.StatusActive, model.StatusPaused:
	default:
		return "", httpx.BadRequest("invalid_status", "Rule status must be draft, active or paused.")
	}
	if status == model.StatusActive {
		if apiErr := s.requireKYC(user); apiErr != nil {
			return "", apiErr
		}
	}
	return status, nil
}

func (s *Service) resolveRuleDestination(ctx context.Context, q store.Q, userID, destType, destID string) (string, *httpx.APIError) {
	destType = strings.ToLower(strings.TrimSpace(destType))
	destID = strings.TrimSpace(destID)
	if destID == "" {
		return "", httpx.BadRequest("invalid_destination", "destinationId is required.")
	}
	switch destType {
	case model.DestWallet:
		w, err := store.GetWallet(ctx, q, userID, destID)
		if err != nil {
			return "", httpx.BadRequest("invalid_destination", "The selected wallet does not exist.")
		}
		if w.Status != model.StatusActive {
			return "", httpx.BadRequest("invalid_destination", "The selected wallet is not active.")
		}
		return w.Name, nil
	case model.DestBeneficiary:
		b, err := store.GetBeneficiary(ctx, q, userID, destID)
		if err != nil {
			return "", httpx.BadRequest("invalid_destination", "The selected beneficiary does not exist.")
		}
		if b.Status != model.StatusActive {
			return "", httpx.BadRequest("invalid_destination", "The selected beneficiary is not active.")
		}
		return b.Name, nil
	default:
		return "", httpx.BadRequest("invalid_destination_type", "destinationType must be wallet or beneficiary.")
	}
}

func (s *Service) nextPriority(ctx context.Context, userID string) (int, error) {
	rules, err := store.ListRules(ctx, s.DB, userID, "")
	if err != nil {
		return 0, err
	}
	max := 0
	for _, r := range rules {
		if r.Priority > max {
			max = r.Priority
		}
	}
	if max >= 10 {
		return 0, httpx.BadRequest("priority_limit", "A maximum of 10 priority levels is supported.")
	}
	return max + 1, nil
}

func (s *Service) CreateRule(ctx context.Context, user *model.User, in CreateRuleInput, ip string) (*model.SplitRule, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, httpx.BadRequest("invalid_name", "Rule name is required and must be 80 characters or fewer.")
	}
	if len([]rune(name)) > 80 {
		return nil, httpx.BadRequest("invalid_name", "Rule name is required and must be 80 characters or fewer.")
	}
	method := strings.TrimSpace(in.AllocationMethod)
	fixed := in.FixedAmount
	percentage := in.Percentage
	bps := in.PercentageBPS
	method, fixed, bps, apiErr := s.validateRuleAllocation(method, fixed, percentage, bps)
	if apiErr != nil {
		return nil, apiErr
	}
	status, apiErr := s.validateRuleStatus(user, in.Status)
	if apiErr != nil {
		return nil, apiErr
	}
	_, apiErr = s.resolveRuleDestination(ctx, s.DB, user.ID, in.DestinationType, in.DestinationID)
	if apiErr != nil {
		return nil, apiErr
	}
	priority := in.Priority
	if priority <= 0 {
		p, err := s.nextPriority(ctx, user.ID)
		if err != nil {
			var apiErr *httpx.APIError
			if errors.As(err, &apiErr) {
				return nil, apiErr
			}
			return nil, s.internal(ctx, "next_rule_priority", err)
		}
		priority = p
	}
	if priority < 1 || priority > 10 {
		return nil, httpx.BadRequest("invalid_priority", "Priority must be between 1 and 10.")
	}
	now := s.now()
	r := &model.SplitRule{
		ID: ids.New(), UserID: user.ID, Name: name, DestinationType: strings.ToLower(in.DestinationType),
		DestinationID: in.DestinationID, AllocationMethod: method, FixedAmount: fixed,
		PercentageBPS: bps, Priority: priority, Status: status, CreatedAt: now, UpdatedAt: now,
	}
	err := s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.CreateRule(ctx, tx, r); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "rule.created", "split_rule", r.ID, ip,
			map[string]any{"method": method, "status": status, "priority": priority})
		return nil
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return nil, httpx.Conflict("rule_exists", "A split rule already exists for this destination.")
		}
		return nil, s.txErr(ctx, "create_rule", err)
	}
	return r, nil
}

func (s *Service) UpdateRule(ctx context.Context, user *model.User, id string, in UpdateRuleInput, ip string) (*model.SplitRule, error) {
	if apiErr := s.requireVerified(user); apiErr != nil {
		return nil, apiErr
	}
	r, err := store.GetRule(ctx, s.DB, user.ID, id)
	if err != nil {
		return nil, s.storeErr(ctx, "update_rule_lookup", err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = r.Name
	}
	if len([]rune(name)) > 80 {
		return nil, httpx.BadRequest("invalid_name", "Rule name is required and must be 80 characters or fewer.")
	}
	method := strings.TrimSpace(in.AllocationMethod)
	if method == "" {
		method = r.AllocationMethod
	}
	fixed := in.FixedAmount
	percentage := in.Percentage
	bps := in.PercentageBPS
	if fixed == nil && percentage == nil && bps == nil {
		fixed = r.FixedAmount
		bps = r.PercentageBPS
		percentage = nil
	}
	method, fixed, bps, apiErr := s.validateRuleAllocation(method, fixed, percentage, bps)
	if apiErr != nil {
		return nil, apiErr
	}
	status := in.Status
	if strings.TrimSpace(status) == "" {
		status = r.Status
	}
	status, apiErr = s.validateRuleStatus(user, status)
	if apiErr != nil {
		return nil, apiErr
	}
	priority := in.Priority
	if priority <= 0 {
		priority = r.Priority
	}
	if priority < 1 || priority > 10 {
		return nil, httpx.BadRequest("invalid_priority", "Priority must be between 1 and 10.")
	}
	r.Name = name
	r.AllocationMethod = method
	r.FixedAmount = fixed
	r.PercentageBPS = bps
	r.Priority = priority
	r.Status = status
	r.UpdatedAt = s.now()
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.UpdateRule(ctx, tx, r); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "rule.updated", "split_rule", r.ID, ip,
			map[string]any{"method": method, "status": status, "priority": priority})
		return nil
	})
	if err != nil {
		return nil, s.txErr(ctx, "update_rule", err)
	}
	return r, nil
}

func (s *Service) DeleteRule(ctx context.Context, user *model.User, id, ip string) error {
	r, err := store.GetRule(ctx, s.DB, user.ID, id)
	if err != nil {
		return s.storeErr(ctx, "delete_rule_lookup", err)
	}
	err = s.DB.Tx(ctx, func(tx *sql.Tx) error {
		if err := store.DeleteRule(ctx, tx, user.ID, r.ID); err != nil {
			return err
		}
		s.audit(ctx, tx, user.ID, user.Role, "rule.deleted", "split_rule", r.ID, ip, nil)
		return nil
	})
	if err != nil {
		return s.txErr(ctx, "delete_rule", err)
	}
	return nil
}

func (s *Service) ListRules(ctx context.Context, userID, status string) ([]model.SplitRule, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && status != model.StatusActive && status != model.StatusDraft && status != model.StatusPaused {
		return nil, httpx.BadRequest("invalid_status", "Status must be active, draft or paused.")
	}
	rules, err := store.ListRules(ctx, s.DB, userID, status)
	if err != nil {
		return nil, s.internal(ctx, "list_rules", err)
	}
	return rules, nil
}

func (s *Service) GetRule(ctx context.Context, userID, id string) (*model.SplitRule, error) {
	r, err := store.GetRule(ctx, s.DB, userID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, httpx.NotFound("rule_not_found", "Split rule not found.")
		}
		return nil, s.internal(ctx, "get_rule", err)
	}
	return r, nil
}
