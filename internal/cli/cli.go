package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jayyu-asl/OpenDataHub/internal/version"
)

const (
	defaultServer = "http://127.0.0.1:8443"
	positionPath  = "path"
	positionQuery = "query"
	bodyFlag      = "body"
	serverFlag    = "server"
	tokenFlag     = "token"
	jsonFlag      = "json"

	verifyAuditChainID = "verifyAuditChain"
)

type auditGap struct {
	Position int64  `json:"position"`
	Code     string `json:"code"`
}

type auditVerification struct {
	Valid    bool      `json:"valid"`
	Entries  int64     `json:"entries"`
	FirstGap *auditGap `json:"first_gap"`
}

var httpMethods = []string{"get", "put", "post", "delete", "patch", "head", "options", "trace"}

type operation struct {
	ID         string
	Method     string
	Path       string
	Summary    string
	Parameters []parameter
	TakesBody  bool
}

type parameter struct {
	Name     string `json:"name"`
	In       string `json:"in"`
	Required bool   `json:"required"`
}

type documentRoute struct {
	OperationID string      `json:"operationId"`
	Summary     string      `json:"summary"`
	Parameters  []parameter `json:"parameters"`
	RequestBody *struct {
		Required bool `json:"required"`
	} `json:"requestBody"`
}

type openAPIDocument struct {
	OpenAPI string                              `json:"openapi"`
	Paths   map[string]map[string]documentRoute `json:"paths"`
}

func Execute(args []string, stdout, stderr io.Writer) error {
	root, err := New(DocumentBytes())
	if err != nil {
		return err
	}
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return root.Execute()
}

func New(source []byte) (*cobra.Command, error) {
	operations, err := decodeOperations(source)
	if err != nil {
		return nil, err
	}

	root := &cobra.Command{
		Use:           "odh",
		Short:         "Operate an OpenDataHub Manager",
		Version:       version.Line("odh"),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("{{.Version}}\n")
	root.PersistentFlags().String(serverFlag, defaultServer, "Manager base URL")
	root.PersistentFlags().String(tokenFlag, "", "bearer token presented to the Manager")
	root.PersistentFlags().Bool(jsonFlag, false, "print the response body as JSON")

	for _, op := range operations {
		root.AddCommand(newOperationCommand(op))
	}
	root.AddCommand(newAdminCommand(), newCACommand(), newRecoverCommand(), newReconcileCommand())
	return root, nil
}

func newOperationCommand(op operation) *cobra.Command {
	command := &cobra.Command{
		Use:   op.ID,
		Short: op.Summary,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return call(cmd, op)
		},
	}

	for _, item := range op.Parameters {
		switch item.In {
		case positionPath:
			command.Flags().String(item.Name, "", "path parameter "+item.Name)
			if err := command.MarkFlagRequired(item.Name); err != nil {
				panic(err)
			}
		case positionQuery:
			command.Flags().String(item.Name, "", "query parameter "+item.Name)
		}
	}
	if op.TakesBody {
		command.Flags().String(bodyFlag, "", "request body: inline JSON, @file or - for stdin")
		if err := command.MarkFlagRequired(bodyFlag); err != nil {
			panic(err)
		}
	}
	return command
}

func call(cmd *cobra.Command, op operation) error {
	server, err := cmd.Flags().GetString(serverFlag)
	if err != nil {
		return err
	}
	token, err := cmd.Flags().GetString(tokenFlag)
	if err != nil {
		return err
	}
	asJSON, err := cmd.Flags().GetBool(jsonFlag)
	if err != nil {
		return err
	}

	endpoint, err := buildEndpoint(cmd, server, op)
	if err != nil {
		return err
	}

	var payload io.Reader
	if op.TakesBody {
		body, err := readBody(cmd)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(body)
	}

	request, err := http.NewRequestWithContext(cmd.Context(), op.Method, endpoint, payload)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if op.TakesBody {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}

	if asJSON {
		cmd.Print(string(body))
		if !bytes.HasSuffix(body, []byte("\n")) && len(body) > 0 {
			cmd.Print("\n")
		}
	} else {
		render(cmd.OutOrStdout(), body)
	}

	if response.StatusCode >= http.StatusBadRequest {
		return fmt.Errorf("the manager refused the request with status %d", response.StatusCode)
	}
	return outcome(op, body)
}

func outcome(op operation, body []byte) error {
	if op.ID != verifyAuditChainID {
		return nil
	}

	var verification auditVerification
	if err := json.Unmarshal(body, &verification); err != nil {
		return fmt.Errorf("%s: cannot read the verification result: %w", op.ID, err)
	}
	if verification.Valid {
		return nil
	}
	if verification.FirstGap == nil {
		return fmt.Errorf("%s: the chain is invalid", op.ID)
	}
	return fmt.Errorf("%s: the chain is invalid at position %d (%s)", op.ID, verification.FirstGap.Position, verification.FirstGap.Code)
}

func buildEndpoint(cmd *cobra.Command, server string, op operation) (string, error) {
	path := op.Path
	query := url.Values{}

	for _, item := range op.Parameters {
		value, err := cmd.Flags().GetString(item.Name)
		if err != nil {
			return "", err
		}
		switch item.In {
		case positionPath:
			path = strings.ReplaceAll(path, "{"+item.Name+"}", url.PathEscape(value))
		case positionQuery:
			if value != "" {
				query.Set(item.Name, value)
			}
		}
	}

	endpoint := strings.TrimSuffix(server, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	return endpoint, nil
}

func readBody(cmd *cobra.Command) ([]byte, error) {
	raw, err := cmd.Flags().GetString(bodyFlag)
	if err != nil {
		return nil, err
	}
	switch {
	case raw == "-":
		return io.ReadAll(cmd.InOrStdin())
	case strings.HasPrefix(raw, "@"):
		return os.ReadFile(strings.TrimPrefix(raw, "@"))
	case raw == "":
		return nil, errors.New("--body carries no payload")
	}
	return []byte(raw), nil
}

func render(w io.Writer, body []byte) {
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		if len(body) > 0 {
			fmt.Fprintln(w, string(body))
		}
		return
	}

	if envelope, ok := fields["error"].(map[string]any); ok {
		code, _ := envelope["code"].(string)
		severity, _ := envelope["severity"].(string)
		fmt.Fprintf(w, "%s %s\n", code, severity)
		if params, ok := envelope["params"].(map[string]any); ok {
			for _, key := range sortedKeys(params) {
				fmt.Fprintf(w, "  %s: %v\n", key, params[key])
			}
		}
		return
	}

	for _, key := range sortedKeys(fields) {
		fmt.Fprintf(w, "%s: %v\n", key, fields[key])
	}
}

func sortedKeys(fields map[string]any) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func decodeOperations(source []byte) ([]operation, error) {
	var document openAPIDocument
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, fmt.Errorf("cli: cannot parse the OpenAPI document: %w", err)
	}
	if document.OpenAPI == "" {
		return nil, errors.New("cli: the OpenAPI document carries no version")
	}

	paths := make([]string, 0, len(document.Paths))
	for path := range document.Paths {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var operations []operation
	for _, path := range paths {
		item := document.Paths[path]
		for _, method := range httpMethods {
			route, ok := item[method]
			if !ok {
				continue
			}
			if route.OperationID == "" {
				return nil, fmt.Errorf("cli: %s %s carries no operationId", strings.ToUpper(method), path)
			}
			operations = append(operations, operation{
				ID:         route.OperationID,
				Method:     strings.ToUpper(method),
				Path:       path,
				Summary:    route.Summary,
				Parameters: route.Parameters,
				TakesBody:  route.RequestBody != nil,
			})
		}
	}
	return operations, nil
}
