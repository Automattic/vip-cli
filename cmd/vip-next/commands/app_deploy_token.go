package commands

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/gql"
	"github.com/Automattic/vip/internal/output"
)

// AppDeployTokenCmd mirrors vip-app-deploy-token and its generate subcommand.
// The generated credential belongs only in the rendered result.
func AppDeployTokenCmd() *cobra.Command {
	parent := &cobra.Command{
		Use:     "deploy-token",
		Short:   "Manage custom deploy access tokens.",
		Example: "  vip-next @example-app.develop app deploy-token generate\n  vip-next @example-app.develop app deploy-token generate --format=json | jq -r '.[0].token'",
	}
	cmd := &cobra.Command{
		Use:     "generate",
		Short:   "Generate a custom deploy access token for an environment.",
		Example: "  vip-next @example-app.develop app deploy-token generate\n  vip-next @example-app.develop app deploy-token generate --format=json",
	}
	addFormatFlagWithShort(cmd)
	parent.AddCommand(buildAppEnvRenderableCmd(cmd, "table", []string{"table", "csv", "json"}, generateDeployToken))
	return parent
}

func generateDeployToken(cmd *cobra.Command, _ []string) (any, error) {
	ae := appctx.FromContext(cmd.Context())
	track := func(phase, reason string) {
		props := map[string]any{"app": ae.App.ID, "env": ae.Env.UniqueLabel}
		if reason != "" {
			props["error"] = reason
		}
		trackEvent("deploy_token_generate_command_"+phase, props)
	}
	track("execute", "")
	if ae.Env.ID == 0 {
		track("error", "Missing environment id")
		return nil, errors.New("Failed to generate deploy token: environment id is missing.")
	}
	response, err := gql.GenerateCustomDeployAccess(gql.WithAllowGQLErrors(cmd.Context()), GetConfig().GQLClient, &gql.GenerateCustomDeployAccessInput{EnvironmentIds: []int64{ae.Env.ID}})
	if err != nil {
		track("error", "Token generation failed")
		return nil, fmt.Errorf("Failed to generate deploy token: %w", err)
	}
	token := response.GenerateCustomDeployAccess
	if token == nil || token.Token == nil || *token.Token == "" || token.ExpiresAt == nil || *token.ExpiresAt == "" {
		track("error", "Missing generateCustomDeployAccess payload")
		return nil, errors.New("Failed to generate deploy token: API returned an empty response.")
	}
	track("success", "")
	trackEvent("command_output", map[string]any{"format": appctx.FormatFromContext(cmd.Context())})
	return output.OrderedRows{{
		{Key: "appId", Value: ae.App.ID}, {Key: "appName", Value: ae.App.Name},
		{Key: "envId", Value: ae.Env.ID}, {Key: "env", Value: ae.Env.UniqueLabel},
		{Key: "token", Value: *token.Token}, {Key: "expiresAt", Value: *token.ExpiresAt},
	}}, nil
}
