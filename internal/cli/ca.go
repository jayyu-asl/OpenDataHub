package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
)

const (
	outFlag      = "out"
	dirFlag      = "dir"
	rootFlag     = "root"
	csrFlag      = "csr"
	dnsFlag      = "dns"
	daysFlag     = "days"
	keystoreFlag = "keystore"
	keyFlag      = "key"
	certFlag     = "cert"

	rootKeyFile         = "root.key"
	rootCertificateFile = "root.crt"
	controllerKeyFile   = "controller.key"
	controllerCSRFile   = "controller.csr"

	rootYears              = 10
	defaultIntermediateDay = 730
	privateKeyMode         = 0o600
	publicFileMode         = 0o644
	caDirectoryMode        = 0o700
)

func newCACommand() *cobra.Command {
	ca := &cobra.Command{
		Use:   "ca",
		Short: "Run the offline controller certificate ceremony",
	}

	ca.AddCommand(newCARootCommand(), newCARequestCommand(), newCASignCommand(), newCAImportCommand(), newCARotateCommand(), newCATrustCommand(), newCAShowCommand())
	return ca
}

func newCARootCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "root",
		Short: "Generate the offline deployment root CA",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return createRoot(cmd)
		},
	}
	command.Flags().String(outFlag, "", "directory that holds the offline root key and certificate")
	_ = command.MarkFlagRequired(outFlag)
	return command
}

func newCARequestCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "request",
		Short: "Generate the controller intermediate key and certificate request",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return createControllerRequest(cmd)
		},
	}
	command.Flags().String(dirFlag, "", "directory that receives the controller key and request")
	command.Flags().String(dnsFlag, "", "DNS name the controller is reached at")
	_ = command.MarkFlagRequired(dirFlag)
	_ = command.MarkFlagRequired(dnsFlag)
	return command
}

func newCASignCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "sign",
		Short: "Sign the controller certificate request with the offline root",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return signControllerRequest(cmd)
		},
	}
	command.Flags().String(rootFlag, "", "directory that holds the offline root key and certificate")
	command.Flags().String(csrFlag, "", "certificate request to sign")
	command.Flags().String(outFlag, "", "file that receives the signed certificate")
	command.Flags().Int(daysFlag, defaultIntermediateDay, "lifetime of the signed certificate in days")
	_ = command.MarkFlagRequired(rootFlag)
	_ = command.MarkFlagRequired(csrFlag)
	_ = command.MarkFlagRequired(outFlag)
	return command
}

func newCAImportCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "import",
		Short: "Seal the controller identity into the managed keystore",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return importControllerIdentity(cmd)
		},
	}
	command.Flags().String(keystoreFlag, "", "path of the age keystore to write")
	command.Flags().String(keyFlag, "", "controller private key")
	command.Flags().String(certFlag, "", "signed controller certificate")
	command.Flags().String(rootFlag, "", "offline root certificate")
	command.Flags().String(dnsFlag, "", "controller DNS name, taken from the certificate when omitted")
	_ = command.MarkFlagRequired(keystoreFlag)
	_ = command.MarkFlagRequired(keyFlag)
	_ = command.MarkFlagRequired(certFlag)
	_ = command.MarkFlagRequired(rootFlag)
	return command
}

func newCARotateCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "rotate",
		Short: "Import the next controller intermediate generation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return rotateControllerGeneration(cmd)
		},
	}
	command.Flags().String(keystoreFlag, "", "path of the age keystore to rotate")
	command.Flags().String(keyFlag, "", "next controller intermediate private key")
	command.Flags().String(certFlag, "", "next controller intermediate certificate")
	_ = command.MarkFlagRequired(keystoreFlag)
	_ = command.MarkFlagRequired(keyFlag)
	_ = command.MarkFlagRequired(certFlag)
	return command
}

func newCATrustCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "trust",
		Short: "Admit a customer root as a management trust anchor",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return admitCustomerRoot(cmd)
		},
	}
	command.Flags().String(keystoreFlag, "", "path of the age keystore to update")
	command.Flags().String(rootFlag, "", "customer root certificate to admit")
	_ = command.MarkFlagRequired(keystoreFlag)
	_ = command.MarkFlagRequired(rootFlag)
	return command
}

func newCAShowCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "show",
		Short: "Report the public facts of the stored controller identity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return showControllerIdentity(cmd)
		},
	}
	command.Flags().String(keystoreFlag, "", "path of the age keystore to read")
	_ = command.MarkFlagRequired(keystoreFlag)
	return command
}

func createRoot(cmd *cobra.Command) error {
	out, err := cmd.Flags().GetString(outFlag)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	root, err := keystore.NewRoot(now, now.AddDate(rootYears, 0, 0))
	if err != nil {
		return err
	}
	keyPEM, err := root.KeyPEM()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(out, caDirectoryMode); err != nil {
		return fmt.Errorf("ca root: cannot create %s", out)
	}
	keyPath := filepath.Join(out, rootKeyFile)
	if err := writeCAFile(keyPath, keyPEM, privateKeyMode); err != nil {
		return err
	}
	certificatePath := filepath.Join(out, rootCertificateFile)
	if err := writeCAFile(certificatePath, root.CertificatePEM(), publicFileMode); err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "certificate: %s\nfingerprint: %s\n", certificatePath, root.Fingerprint())
	return err
}

func createControllerRequest(cmd *cobra.Command) error {
	dir, err := cmd.Flags().GetString(dirFlag)
	if err != nil {
		return err
	}
	dnsName, err := cmd.Flags().GetString(dnsFlag)
	if err != nil {
		return err
	}

	request, err := keystore.NewControllerRequest(dnsName)
	if err != nil {
		return err
	}
	keyPEM, err := request.KeyPEM()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, caDirectoryMode); err != nil {
		return fmt.Errorf("ca request: cannot create %s", dir)
	}
	keyPath := filepath.Join(dir, controllerKeyFile)
	if err := writeCAFile(keyPath, keyPEM, privateKeyMode); err != nil {
		return err
	}
	csrPath := filepath.Join(dir, controllerCSRFile)
	if err := writeCAFile(csrPath, request.CSRPEM(), publicFileMode); err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "key: %s\nrequest: %s\n", keyPath, csrPath)
	return err
}

func signControllerRequest(cmd *cobra.Command) error {
	rootDirectory, err := cmd.Flags().GetString(rootFlag)
	if err != nil {
		return err
	}
	csrPath, err := cmd.Flags().GetString(csrFlag)
	if err != nil {
		return err
	}
	outPath, err := cmd.Flags().GetString(outFlag)
	if err != nil {
		return err
	}
	days, err := cmd.Flags().GetInt(daysFlag)
	if err != nil {
		return err
	}
	if days <= 0 {
		return fmt.Errorf("ca sign: --%s must be a positive number of days", daysFlag)
	}

	root, err := readRoot(rootDirectory)
	if err != nil {
		return err
	}
	requestPEM, err := os.ReadFile(csrPath)
	if err != nil {
		return fmt.Errorf("ca sign: cannot read %s", csrPath)
	}
	request, err := keystore.ParseRequestPEM(requestPEM)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	certificate, err := keystore.SignIntermediate(root, request, now, now.AddDate(0, 0, days))
	if err != nil {
		return err
	}
	if err := writeCAFile(outPath, keystore.EncodeCertificatePEM(certificate), publicFileMode); err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "certificate: %s\nfingerprint: %s\n", outPath, keystore.Fingerprint(certificate))
	return err
}

func importControllerIdentity(cmd *cobra.Command) error {
	keystorePath, err := cmd.Flags().GetString(keystoreFlag)
	if err != nil {
		return err
	}
	keyPath, err := cmd.Flags().GetString(keyFlag)
	if err != nil {
		return err
	}
	certificatePath, err := cmd.Flags().GetString(certFlag)
	if err != nil {
		return err
	}
	rootPath, err := cmd.Flags().GetString(rootFlag)
	if err != nil {
		return err
	}
	dnsName, err := cmd.Flags().GetString(dnsFlag)
	if err != nil {
		return err
	}

	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return fmt.Errorf("ca import: cannot read %s", keyPath)
	}
	certificatePEM, err := os.ReadFile(certificatePath)
	if err != nil {
		return fmt.Errorf("ca import: cannot read %s", certificatePath)
	}
	rootPEM, err := os.ReadFile(rootPath)
	if err != nil {
		return fmt.Errorf("ca import: cannot read %s", rootPath)
	}

	if dnsName == "" {
		certificate, err := keystore.ParseCertificatePEM(certificatePEM)
		if err != nil {
			return err
		}
		if len(certificate.DNSNames) == 0 {
			return fmt.Errorf("ca import: the certificate carries no DNS name, pass --%s", dnsFlag)
		}
		dnsName = certificate.DNSNames[0]
	}

	now := time.Now().UTC()
	identity, err := keystore.NewIdentity(keystore.Material{
		DNSName:        dnsName,
		KeyPEM:         keyPEM,
		CertificatePEM: certificatePEM,
		RootPEM:        rootPEM,
	}, now)
	if err != nil {
		return err
	}

	if err := keystore.Seal(cmd.Context(), keystorePath, os.Getenv(config.EnvKeystorePassphrase), identity); err != nil {
		return err
	}
	if err := os.Remove(keyPath); err != nil {
		return fmt.Errorf("ca import: the keystore is sealed but the plaintext key %s remains", keyPath)
	}

	expiresAt, err := identity.ExpiresAt()
	if err != nil {
		return err
	}
	fingerprint, err := identity.Fingerprint()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "keystore: %s\ndns_name: %s\nfingerprint: %s\nexpires_at: %s\n",
		keystorePath, identity.DNSName, fingerprint, expiresAt.Format(time.RFC3339))
	return err
}

func rotateControllerGeneration(cmd *cobra.Command) error {
	keystorePath, err := cmd.Flags().GetString(keystoreFlag)
	if err != nil {
		return err
	}
	keyPath, err := cmd.Flags().GetString(keyFlag)
	if err != nil {
		return err
	}
	certificatePath, err := cmd.Flags().GetString(certFlag)
	if err != nil {
		return err
	}

	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return fmt.Errorf("ca rotate: cannot read %s", keyPath)
	}
	certificatePEM, err := os.ReadFile(certificatePath)
	if err != nil {
		return fmt.Errorf("ca rotate: cannot read %s", certificatePath)
	}

	_, generation, err := keystore.Rotate(cmd.Context(), keystorePath, os.Getenv(config.EnvKeystorePassphrase), keyPEM, certificatePEM)
	if err != nil {
		return err
	}
	if err := os.Remove(keyPath); err != nil {
		return fmt.Errorf("ca rotate: the keystore is sealed but the plaintext key %s remains", keyPath)
	}

	fingerprint, err := generation.Fingerprint()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "keystore: %s\ngeneration: %d\nfingerprint: %s\nexpires_at: %s\n",
		keystorePath, generation.Generation, fingerprint, generation.NotAfter.Format(time.RFC3339))
	return err
}

func admitCustomerRoot(cmd *cobra.Command) error {
	keystorePath, err := cmd.Flags().GetString(keystoreFlag)
	if err != nil {
		return err
	}
	rootPath, err := cmd.Flags().GetString(rootFlag)
	if err != nil {
		return err
	}

	rootPEM, err := os.ReadFile(rootPath)
	if err != nil {
		return fmt.Errorf("ca trust: cannot read %s", rootPath)
	}
	identity, err := keystore.Trust(cmd.Context(), keystorePath, os.Getenv(config.EnvKeystorePassphrase), rootPEM)
	if err != nil {
		return err
	}
	trusted, err := identity.TrustedRootCertificates()
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "keystore: %s\ntrusted_roots: %d\nfingerprint: %s\n",
		keystorePath, len(trusted), keystore.Fingerprint(trusted[len(trusted)-1]))
	return err
}

func showControllerIdentity(cmd *cobra.Command) error {
	keystorePath, err := cmd.Flags().GetString(keystoreFlag)
	if err != nil {
		return err
	}

	identity, err := keystore.Open(cmd.Context(), keystorePath, os.Getenv(config.EnvKeystorePassphrase))
	if err != nil {
		return err
	}
	fingerprint, err := identity.Fingerprint()
	if err != nil {
		return err
	}
	expiresAt, err := identity.ExpiresAt()
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()
	if _, err := fmt.Fprintf(out, "dns_name: %s\nfingerprint: %s\nexpires_at: %s\n",
		identity.DNSName, fingerprint, expiresAt.Format(time.RFC3339)); err != nil {
		return err
	}
	for _, generation := range identity.Generations() {
		generationFingerprint, err := generation.Fingerprint()
		if err != nil {
			return err
		}
		state := "retired"
		if generation.Active {
			state = "active"
		}
		if _, err := fmt.Fprintf(out, "generation: %d %s %s %s\n",
			generation.Generation, state, generationFingerprint, generation.NotAfter.Format(time.RFC3339)); err != nil {
			return err
		}
	}
	trusted, err := identity.TrustedRootCertificates()
	if err != nil {
		return err
	}
	for _, root := range trusted {
		if _, err := fmt.Fprintf(out, "trusted_root: %s %s\n",
			keystore.Fingerprint(root), root.NotAfter.UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	return nil
}

func readRoot(directory string) (keystore.RootCA, error) {
	keyPEM, err := os.ReadFile(filepath.Join(directory, rootKeyFile))
	if err != nil {
		return keystore.RootCA{}, fmt.Errorf("ca sign: cannot read the offline root key in %s", directory)
	}
	certificatePEM, err := os.ReadFile(filepath.Join(directory, rootCertificateFile))
	if err != nil {
		return keystore.RootCA{}, fmt.Errorf("ca sign: cannot read the offline root certificate in %s", directory)
	}

	key, err := keystore.ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		return keystore.RootCA{}, err
	}
	certificate, err := keystore.ParseCertificatePEM(certificatePEM)
	if err != nil {
		return keystore.RootCA{}, err
	}
	return keystore.RootCA{Certificate: certificate, Key: key}, nil
}

func writeCAFile(path string, payload []byte, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("ca: cannot write %s", path)
	}
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return fmt.Errorf("ca: cannot write %s", path)
	}
	if _, err := file.Write(payload); err != nil {
		_ = file.Close()
		return fmt.Errorf("ca: cannot write %s", path)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("ca: cannot write %s", path)
	}
	return nil
}
