package tui

import (
	"github.com/evictedcucumber/packwiz/modrinth"
)

// checkBackend is what the check screen needs of the pack: checking it, working out what could be fixed and fixing it.
type checkBackend interface {
	// checkPack checks the pack as "packwiz validate" does, which asks Modrinth about mods that record no dependencies.
	checkPack() (*modrinth.Check, error)
	// planFixes checks the pack and works out what to change to fix what that finds, as "packwiz fix" does, which also needs
	// the network. It returns the check as well, as what is planned is only right for the pack as it was checked.
	planFixes() (*modrinth.Check, *modrinth.Fixes, error)
	// applyFixes makes the changes, to the pack as it is now, and says how many files it changed.
	applyFixes(fixes *modrinth.Fixes) (changed int, err error)
}

func (packBackend) checkPack() (*modrinth.Check, error) {
	pack, err := loadPack()
	if err != nil {
		return nil, err
	}
	index, err := pack.LoadIndex()
	if err != nil {
		return nil, err
	}
	return modrinth.CheckPack(pack, index), nil
}

func (b packBackend) planFixes() (*modrinth.Check, *modrinth.Fixes, error) {
	check, err := b.checkPack()
	if err != nil {
		return nil, nil, err
	}
	return check, check.PlanFixes(), nil
}

func (packBackend) applyFixes(fixes *modrinth.Fixes) (int, error) {
	return fixes.Apply()
}
