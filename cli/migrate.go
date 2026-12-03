package cli

import (
	"fmt"

	"github.com/rcy/whatever/app"
)

type MigrateCmd struct{}

func (c *MigrateCmd) Run(a *app.App) error {
	count, err := a.Migrator.MigrateFromSQLite(a.EvokeFile)
	if err != nil {
		return err
	}
	fmt.Printf("Migrated %d events\n", count)
	return nil
}
