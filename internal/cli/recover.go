package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
)

const (
	packageFlag = "package"
	backupFlag  = "backup"
)

func newRecoverCommand() *cobra.Command {
	recover := &cobra.Command{
		Use:   "recover",
		Short: "Restore a Manager from a Recovery Package with no running Manager",
	}
	recover.AddCommand(newRecoverExportCommand(), newRecoverTrustCommand(), newRecoverKeystoreCommand(), newRecoverDatabaseCommand())
	return recover
}

func newRecoverExportCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "export",
		Short: "Write a Recovery Package from the configuration, keystore, schema ledger and operation tables",
		Long: "Write a Recovery Package without a running Manager. The package is sealed with ODH_RECOVERY_PASSPHRASE " +
			"and the managed keystore is opened with ODH_KEYSTORE_PASSPHRASE. It carries no identity or policy snapshot.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return exportRecoveryPackage(cmd)
		},
	}
	command.Flags().String(configFlag, "", "path to the Manager configuration file")
	command.Flags().String(packageFlag, "", "path of the Recovery Package to write")
	command.Flags().String(backupFlag, "", "native database dump to record in the package")
	_ = command.MarkFlagRequired(configFlag)
	_ = command.MarkFlagRequired(packageFlag)
	return command
}

func newRecoverTrustCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "trust",
		Short: "Verify the package controller chain and admit its trust anchors into the keystore",
		Long: "Decrypt the package with ODH_RECOVERY_PASSPHRASE and admit its anchors into the keystore opened with " +
			"ODH_KEYSTORE_PASSPHRASE. Without --keystore it validates the package and reports the anchors without writing.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return restoreRecoveryTrust(cmd)
		},
	}
	command.Flags().String(packageFlag, "", "path of the Recovery Package to read")
	command.Flags().String(keystoreFlag, "", "path of the age keystore to admit the anchors into")
	_ = command.MarkFlagRequired(packageFlag)
	return command
}

func newRecoverKeystoreCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "keystore",
		Short: "Verify the sealed keystore of the package and restore it atomically",
		Long: "Decrypt the package with ODH_RECOVERY_PASSPHRASE, open the sealed keystore with ODH_KEYSTORE_PASSPHRASE, " +
			"and write it mode 0600 to --out or to the path the package records.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return restoreRecoveryKeystore(cmd)
		},
	}
	command.Flags().String(packageFlag, "", "path of the Recovery Package to read")
	command.Flags().String(outFlag, "", "path that receives the restored keystore, taken from the package when omitted")
	_ = command.MarkFlagRequired(packageFlag)
	return command
}

func newRecoverDatabaseCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "db",
		Short: "Verify the database manifest against the embedded migrations and print the native restore steps",
		Long: "Decrypt the package with ODH_RECOVERY_PASSPHRASE and compare its engine, schema versions and checksums " +
			"with the migration set embedded in this binary. It never connects to a database.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return verifyRecoveryDatabase(cmd)
		},
	}
	command.Flags().String(packageFlag, "", "path of the Recovery Package to read")
	command.Flags().String(backupFlag, "", "native database dump to verify against the package")
	_ = command.MarkFlagRequired(packageFlag)
	return command
}

func newReconcileCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "reconcile",
		Short: "List the unresolved intents and stale ownership recorded in the package, oldest lease first",
		Long: "Decrypt the package with ODH_RECOVERY_PASSPHRASE and list what recovery starts from. " +
			"It writes nothing and refuses an operations export older than a day.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return reconcileRecoveryPackage(cmd)
		},
	}
	command.Flags().String(packageFlag, "", "path of the Recovery Package to read")
	_ = command.MarkFlagRequired(packageFlag)
	return command
}

func exportRecoveryPackage(cmd *cobra.Command) error {
	configPath, err := cmd.Flags().GetString(configFlag)
	if err != nil {
		return err
	}
	packagePath, err := cmd.Flags().GetString(packageFlag)
	if err != nil {
		return err
	}
	backupPath, err := cmd.Flags().GetString(backupFlag)
	if err != nil {
		return err
	}

	pkg, err := recovery.Export(cmd.Context(), recovery.ExportOptions{
		ConfigPath:         configPath,
		PackagePath:        packagePath,
		BackupPath:         backupPath,
		KeystorePassphrase: os.Getenv(config.EnvKeystorePassphrase),
		RecoveryPassphrase: os.Getenv(recovery.EnvRecoveryPassphrase),
	})
	if err != nil {
		return err
	}

	backup := "none"
	if pkg.Database.Backup != nil {
		backup = fmt.Sprintf("%s %d bytes", pkg.Database.Backup.SHA256, pkg.Database.Backup.Bytes)
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(),
		"package: %s\ncreated_at: %s\ncontroller: %s %s\ntrust_anchors: %d\nengine: %s\nversions: %d\nbackup: %s\nunresolved: %d\nstale_ownership: %d\n",
		packagePath,
		pkg.CreatedAt.Format(time.RFC3339),
		pkg.Controller.DNSName,
		pkg.Controller.Fingerprint,
		len(pkg.TrustAnchors),
		pkg.Database.Engine,
		len(pkg.Database.Versions),
		backup,
		len(pkg.Operations.Unresolved),
		len(pkg.Operations.StaleOwnership))
	return err
}

func restoreRecoveryTrust(cmd *cobra.Command) error {
	packagePath, err := cmd.Flags().GetString(packageFlag)
	if err != nil {
		return err
	}
	keystorePath, err := cmd.Flags().GetString(keystoreFlag)
	if err != nil {
		return err
	}

	result, err := recovery.RestoreTrust(cmd.Context(), recovery.TrustOptions{
		PackagePath:        packagePath,
		KeystorePath:       keystorePath,
		RecoveryPassphrase: os.Getenv(recovery.EnvRecoveryPassphrase),
		KeystorePassphrase: os.Getenv(config.EnvKeystorePassphrase),
	})
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "controller: %s %s\nanchors: %d\nkeystore: %s\nadmitted: %d\n",
		result.DNSName, result.Fingerprint, len(result.Anchors), keystorePathOrNone(keystorePath), result.Admitted); err != nil {
		return err
	}
	for _, anchor := range result.Anchors {
		if _, err := fmt.Fprintf(out, "anchor: %s\n", anchor); err != nil {
			return err
		}
	}
	return nil
}

func restoreRecoveryKeystore(cmd *cobra.Command) error {
	packagePath, err := cmd.Flags().GetString(packageFlag)
	if err != nil {
		return err
	}
	outPath, err := cmd.Flags().GetString(outFlag)
	if err != nil {
		return err
	}

	result, err := recovery.RestoreKeystore(cmd.Context(), recovery.KeystoreOptions{
		PackagePath:        packagePath,
		OutPath:            outPath,
		RecoveryPassphrase: os.Getenv(recovery.EnvRecoveryPassphrase),
		KeystorePassphrase: os.Getenv(config.EnvKeystorePassphrase),
	})
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "keystore: %s\ndns_name: %s\nfingerprint: %s\n",
		result.Path, result.DNSName, result.Fingerprint)
	return err
}

func verifyRecoveryDatabase(cmd *cobra.Command) error {
	packagePath, err := cmd.Flags().GetString(packageFlag)
	if err != nil {
		return err
	}
	backupPath, err := cmd.Flags().GetString(backupFlag)
	if err != nil {
		return err
	}

	result, err := recovery.VerifyDatabase(cmd.Context(), recovery.DatabaseOptions{
		PackagePath:        packagePath,
		BackupPath:         backupPath,
		RecoveryPassphrase: os.Getenv(recovery.EnvRecoveryPassphrase),
	})
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	backup := "none"
	if result.Backup != nil {
		backup = fmt.Sprintf("%s %d bytes verified", result.Backup.SHA256, result.Backup.Bytes)
	}
	if _, err := fmt.Fprintf(out, "engine: %s\nversions: %d\nbackup: %s\nrestore:\n", result.Engine, len(result.Versions), backup); err != nil {
		return err
	}
	for _, step := range result.Restore {
		if _, err := fmt.Fprintf(out, "  %s\n", step); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, "startup_checks:"); err != nil {
		return err
	}
	for _, check := range result.Checks {
		if _, err := fmt.Fprintf(out, "  %s\n", check); err != nil {
			return err
		}
	}
	return nil
}

func reconcileRecoveryPackage(cmd *cobra.Command) error {
	packagePath, err := cmd.Flags().GetString(packageFlag)
	if err != nil {
		return err
	}

	result, err := recovery.Reconcile(recovery.ReconcileOptions{
		PackagePath:        packagePath,
		RecoveryPassphrase: os.Getenv(recovery.EnvRecoveryPassphrase),
	})
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "package: %s\ngenerated_at: %s\nunresolved: %d\n",
		packagePath, result.GeneratedAt.Format(time.RFC3339), len(result.Unresolved)); err != nil {
		return err
	}
	for _, intent := range result.Unresolved {
		holder := "none"
		if intent.Holder != nil {
			holder = *intent.Holder
		}
		lease := "none"
		if intent.LeaseExpiresAt != nil {
			lease = intent.LeaseExpiresAt.Format(time.RFC3339)
		}
		if _, err := fmt.Fprintf(out, "  intent=%s operation=%s target=%s state=%s holder=%s lease=%s\n",
			intent.IntentID, intent.OperationID, intent.TargetRef, intent.State, holder, lease); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(out, "stale_ownership: %d\n", len(result.StaleOwnership)); err != nil {
		return err
	}
	for _, row := range result.StaleOwnership {
		if _, err := fmt.Fprintf(out, "  intent=%s holder=%s lease=%s\n",
			row.IntentID, row.Holder, row.LeaseExpiresAt.Format(time.RFC3339)); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, "mutations: none")
	return err
}

func keystorePathOrNone(path string) string {
	if path == "" {
		return "unchanged"
	}
	return path
}
