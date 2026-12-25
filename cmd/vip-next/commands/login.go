package commands

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/Automattic/vip/internal/auth"
	"github.com/Automattic/vip/internal/gql"
	"github.com/Automattic/vip/internal/keychain"
	"github.com/Automattic/vip/internal/telemetry"
)

// trackerAdapter adapts the package trackEvent helper to auth.Tracker.
type trackerAdapter struct{ track func(string, map[string]any) }

func (a trackerAdapter) Track(name string, props map[string]any) {
	if a.track != nil {
		a.track(name, props)
	}
}

// LoginCmd returns `vip login`. Node parity: src/bin/vip.js runLoginFlow
// (the flow lives in internal/auth/login.go and is already tested). login is
// on the auth-bypass list, so it builds its own Store + tracker.
func LoginCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "login",
		Short:         "Authenticate VIP-CLI with a Personal Access Token",
		Long:          "Authenticate your installation of VIP-CLI with your Personal Access Token.",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if auth.EnvironmentTokenConfigured() {
				return fmt.Errorf("%s is active. Unset it before using `vip login` to store a different token", auth.EnvironmentTokenName)
			}
			cfg := GetConfig()
			store := auth.NewStore(keychain.New(cfg.APIHost))

			flow := NewLoginFlow(cfg.APIHost, store, cfg.Tracker)

			if _, err := flow.Run(); err != nil {
				// Node parity: cancel + printed validation failures end the command
				// without a non-zero exit (the flow already printed the message).
				// Only unexpected errors (keychain Save, prompt I/O) surface as exit 1.
				if errors.Is(err, auth.ErrLoginCancelled) || auth.IsHandledLoginError(err) {
					return nil
				}
				return err
			}
			return nil
		},
	}
}

// NewLoginFlow is used by explicit login and bootstrap login. Bind the new
// session before the alias and success events query staff status.
func NewLoginFlow(host string, store *auth.Store, tracker *telemetry.Tracker) *auth.LoginFlow {
	if tracker == nil {
		return auth.NewProductionLoginFlow(store, nil, nil)
	}
	return auth.NewProductionLoginFlow(store, trackerAdapter{track: tracker.TrackEvent}, func(tok *auth.Token) {
		ConfigureStaffLookup(tracker, host, tok.Raw)
		tracker.AliasUser(tok.ID)
	})
}

// ConfigureStaffLookup resolves the staff flag lazily once per session. This metadata request must
// never trigger a login, retry, step-up flow or process exit.
func ConfigureStaffLookup(tracker *telemetry.Tracker, host, token string) {
	if tracker == nil || tracker.Disabled || token == "" {
		return
	}
	client, ok := tracker.Client.(*telemetry.TracksClient)
	if !ok {
		return
	}
	client.IsVIP = sync.OnceValue(func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		api := graphql.NewClient(host+"/graphql", gql.NewClient(gql.Config{APIHost: host, Token: token}))
		res, err := gql.IsVIP(ctx, api)
		return err == nil && res != nil && res.Me != nil && res.Me.IsVIP != nil && *res.Me.IsVIP
	})
}
