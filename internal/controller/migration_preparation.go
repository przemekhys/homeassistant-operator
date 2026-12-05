package controller

// Preparation-only logic is intentionally represented by
// MigrationPreparationObserver and invoked before execution request acceptance.
// Concrete probe resource creation remains owned by the existing isolation
// preparation implementation.
