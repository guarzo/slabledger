package inventory

import "context"

// DHListingPatchRetryError identifies a repeatable same-target listing PATCH,
// not proof that DH made no changes. It must never wrap a channel-sync failure.
type DHListingPatchRetryError struct {
	Cause            error
	RecreateEligible bool
}

func (e *DHListingPatchRetryError) Error() string { return e.Cause.Error() }
func (e *DHListingPatchRetryError) Unwrap() error { return e.Cause }

// DHListingServerError identifies a received DH 5xx for the listing PATCH.
// It is the only uncertainty class that authorizes inventory re-creation.
type DHListingServerError struct{ Cause error }

func (e *DHListingServerError) Error() string { return e.Cause.Error() }
func (e *DHListingServerError) Unwrap() error { return e.Cause }

// DHListingRetryRepository saves permission to resume an immutable listing.
type DHListingRetryRepository interface {
	EnableDHListingRetry(context.Context, string, *DHMutationAttempt) error
}
