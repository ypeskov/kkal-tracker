package profile

import (
	"errors"
	"log/slog"
	"net/http"

	profileservice "ypeskov/kkal-tracker/internal/services/profile"

	"github.com/labstack/echo/v5"
)

type Handler struct {
	profileService profileservice.Servicer
	logger         *slog.Logger
}

func NewProfileHandler(profileService profileservice.Servicer, logger *slog.Logger) *Handler {
	return &Handler{
		profileService: profileService,
		logger:         logger,
	}
}

// GetProfile returns the current user's profile
func (h *Handler) GetProfile(c *echo.Context) error {
	userID := c.Get("user_id").(int)
	h.logger.Debug("GetProfile called", "user_id", userID)

	// Service returns DTO directly
	profile, err := h.profileService.GetProfile(userID)
	if err != nil {
		h.logger.Error("Failed to get user profile", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to get user profile")
	}

	h.logger.Debug("GetProfile returning profile", "user_id", userID, "email", profile.Email)
	return c.JSON(http.StatusOK, profile)
}

// UpdateProfile updates the current user's profile
func (h *Handler) UpdateProfile(c *echo.Context) error {
	userID := c.Get("user_id").(int)
	h.logger.Debug("UpdateProfile called", "user_id", userID)

	// Bind to DTO which has validation tags
	var req profileservice.ProfileUpdateRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Debug("UpdateProfile failed - invalid request body", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid request")
	}

	// Validate request
	if err := c.Validate(&req); err != nil {
		h.logger.Debug("UpdateProfile failed - validation error", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}

	// Get current profile to preserve email (email is used as login and cannot be changed by users)
	currentProfile, err := h.profileService.GetProfile(userID)
	if err != nil {
		h.logger.Error("Failed to get current profile", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to get current profile")
	}

	// Always use current email - users cannot change their login email
	// Service layer still supports email updates for potential future admin functionality
	req.Email = currentProfile.Email

	h.logger.Debug("UpdateProfile request", "user_id", userID, "email", req.Email, "first_name", req.FirstName, "last_name", req.LastName)

	// Pass DTO directly to service - service handles conversion
	if err := h.profileService.UpdateProfile(userID, &req); err != nil {
		h.logger.Error("Failed to update profile", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to update profile")
	}

	// Return updated profile
	h.logger.Debug("UpdateProfile successful", "user_id", userID)
	return h.GetProfile(c)
}

// SetWeightGoal sets a weight goal for the current user
func (h *Handler) SetWeightGoal(c *echo.Context) error {
	userID := c.Get("user_id").(int)
	h.logger.Debug("SetWeightGoal called", "user_id", userID)

	var req profileservice.WeightGoalRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Debug("SetWeightGoal failed - invalid request body", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusBadRequest, "Invalid request")
	}

	if err := c.Validate(&req); err != nil {
		h.logger.Debug("SetWeightGoal failed - validation error", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}

	if err := h.profileService.SetWeightGoal(userID, &req); err != nil {
		h.logger.Error("Failed to set weight goal", "user_id", userID, "error", err)

		if errors.Is(err, profileservice.ErrNoWeightData) {
			return echo.NewHTTPError(http.StatusBadRequest, "No weight data available. Please add a weight entry first.")
		}
		if errors.Is(err, profileservice.ErrTargetDateInPast) {
			return echo.NewHTTPError(http.StatusBadRequest, "Target date must be in the future")
		}
		if errors.Is(err, profileservice.ErrStartDateInFuture) {
			return echo.NewHTTPError(http.StatusBadRequest, "Start date must not be in the future")
		}
		if errors.Is(err, profileservice.ErrInvalidGoal) {
			return echo.NewHTTPError(http.StatusBadRequest, "Invalid goal parameters")
		}

		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to set weight goal")
	}

	// Return the goal progress
	return h.GetWeightGoalProgress(c)
}

// ClearWeightGoal clears the weight goal for the current user
func (h *Handler) ClearWeightGoal(c *echo.Context) error {
	userID := c.Get("user_id").(int)
	h.logger.Debug("ClearWeightGoal called", "user_id", userID)

	if err := h.profileService.ClearWeightGoal(userID); err != nil {
		h.logger.Error("Failed to clear weight goal", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to clear weight goal")
	}

	return c.NoContent(http.StatusNoContent)
}

// GetWeightGoalProgress returns the current weight goal progress
func (h *Handler) GetWeightGoalProgress(c *echo.Context) error {
	userID := c.Get("user_id").(int)
	h.logger.Debug("GetWeightGoalProgress called", "user_id", userID)

	progress, err := h.profileService.GetWeightGoalProgress(userID)
	if err != nil {
		if errors.Is(err, profileservice.ErrGoalNotSet) {
			return c.JSON(http.StatusOK, nil) // No goal set
		}
		if errors.Is(err, profileservice.ErrNoWeightData) {
			return echo.NewHTTPError(http.StatusBadRequest, "No weight data available")
		}

		h.logger.Error("Failed to get weight goal progress", "user_id", userID, "error", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "Failed to get weight goal progress")
	}

	return c.JSON(http.StatusOK, progress)
}

// RegisterRoutes registers the profile routes
func (h *Handler) RegisterRoutes(g *echo.Group) {
	g.GET("/profile", h.GetProfile)
	g.PUT("/profile", h.UpdateProfile)
	g.PUT("/profile/goal", h.SetWeightGoal)
	g.DELETE("/profile/goal", h.ClearWeightGoal)
	g.GET("/profile/goal", h.GetWeightGoalProgress)
}

// RegisterV1Routes registers what an API key may use: the profile is read-only there
func (h *Handler) RegisterV1Routes(g *echo.Group) {
	g.GET("/profile", h.GetProfile)
	g.GET("/profile/goal", h.GetWeightGoalProgress)
	g.PUT("/profile/goal", h.SetWeightGoal)
	g.DELETE("/profile/goal", h.ClearWeightGoal)
}
