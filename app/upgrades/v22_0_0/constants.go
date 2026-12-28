package v22_0_0

const (
	// UpgradeName is the on-chain governance upgrade plan name for the V2
	// 10-trillion token relaunch & security hardening release (cut cleanly from
	// production v20.5.0).
	//
	// Keep this the first quoted string in this file: tests/e2e/upgrade parses
	// the first quoted string of every app/upgrades/*/constants.go as a version.
	UpgradeName = "v22.0.0"

	// MaxValidatorsV2 sets the active consensus validator cap (#4).
	MaxValidatorsV2 uint32 = 27

	// V2AtosPerErc20 switches the bridge peg from 100:1 (old 100B ERC-20) to
	// 1:1 (new 10T ERC-20).
	V2AtosPerErc20 uint64 = 1
)
