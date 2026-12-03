package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	configFlag   = "config"
	bootstrapTTL = "ttl"
	openLimit    = 15 * time.Second
)

func newAdminCommand() *cobra.Command {
	admin := &cobra.Command{
		Use:   "admin",
		Short: "Administer the Manager host without a running Manager",
	}

	bootstrap := &cobra.Command{
		Use:   "bootstrap",
		Short: "Issue a single-use token that creates the first administrator",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return issueBootstrapToken(cmd)
		},
	}
	bootstrap.Flags().String(configFlag, "", "path to the Manager configuration file")
	_ = bootstrap.MarkFlagRequired(configFlag)

	admin.AddCommand(bootstrap)
	return admin
}

func issueBootstrapToken(cmd *cobra.Command) error {
	path, err := cmd.Flags().GetString(configFlag)
	if err != nil {
		return err
	}

	cfg, err := config.Load(path)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(cmd.Context(), openLimit)
	defer cancel()

	database, err := store.Open(ctx, cfg.Database.DSN)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()

	if err := store.Migrate(ctx, database); err != nil {
		return err
	}

	issued, err := auth.IssueBootstrapToken(ctx, database, cfg.Auth.Policy().BootstrapTTL)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "token: %s\nexpires_at: %s\n", issued.Token, issued.ExpiresAt.Format(time.RFC3339))
	return err
}
