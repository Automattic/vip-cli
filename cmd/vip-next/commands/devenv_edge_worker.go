package commands

import (
	"context"
	"errors"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/devenv"
	"github.com/Automattic/vip/internal/edgeworkers"
	"github.com/spf13/cobra"
)

type localWorkerKey struct{}

func devEnvEdgeWorkerCmd() *cobra.Command {
	return newEdgeWorkersCmd(edgeWorkersDeps{local: true, Service: edgeworkers.Service{Builder: edgeworkers.Compiler{}}})
}

// Resolve and lock exactly one local site for the complete plan/apply cycle.
// The local selector never falls through to the hosted GraphQL client.
func localWorkerTarget(next appctx.RunFunc) appctx.RunFunc {
	return func(c *cobra.Command, args []string) error {
		for _, flag := range []string{"app", "env"} {
			if c.Flags().Changed(flag) {
				return errors.New("use --slug to target a local environment")
			}
		}
		if err := rejectAppEnvAlias(c); err != nil {
			return err
		}
		slug, err := ResolveSlug(c)
		if err != nil {
			return err
		}
		store, err := devenv.OpenLocalWorkers(c.Context(), slug)
		if err != nil {
			return err
		}
		defer store.Close()
		ctx := appctx.WithAppEnv(c.Context(), &appctx.AppEnv{App: appctx.App{Name: slug}, Env: appctx.Env{Type: "local"}})
		c.SetContext(context.WithValue(ctx, localWorkerKey{}, store))
		return next(c, args)
	}
}
