package cli

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/digglife/cmcli/internal/catalog"
	"github.com/spf13/cobra"
)

func (a *app) find(id string) (catalog.Operation, error) {
	for _, op := range a.operations {
		if op.ID == id {
			return op, nil
		}
	}
	return catalog.Operation{}, usagef("unknown operation %q; run cmcli operations list", id)
}

func requestFlags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringArray("query", nil, "query parameter NAME=VALUE (repeatable)")
	flags.String("data", "", "body: inline JSON, @FILE, or @- for stdin")
	flags.String("content-type", "application/json", "request content type")
	flags.Bool("yes", false, "confirm a request that may change server state")
	flags.String("file", "", "save response to a new file; '-' writes raw bytes to stdout")
	flags.Bool("all", false, "fetch all remaining pages (paged GET operations only)")
	flags.Int("max-pages", 1000, "maximum pages fetched with --all; exceeding it is an error")
}

func (a *app) callCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "call OPERATION", Short: "Call any of the 188 regular-user API operations", Args: exactArgs(1)}
	requestFlags(cmd)
	cmd.Flags().StringArray("path", nil, "path parameter NAME=VALUE (repeatable)")
	ids := make([]string, 0, len(a.operations))
	for _, op := range a.operations {
		ids = append(ids, op.ID)
	}
	cmd.ValidArgs = ids
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		op, err := a.find(args[0])
		if err != nil {
			return err
		}
		pathInputs, _ := cmd.Flags().GetStringArray("path")
		path, query, err := a.prepare(cmd, op, pathInputs, false)
		if err != nil {
			return err
		}
		return a.request(cmd, op.Method, path, query, &op)
	}
	return cmd
}

func (a *app) rawCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "api METHOD /PATH", Short: "Send a raw request relative to the configured v2 server", Args: exactArgs(2)}
	requestFlags(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		method := strings.ToUpper(args[0])
		if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}, method) {
			return usagef("unsupported HTTP method %q", method)
		}
		entries, _ := cmd.Flags().GetStringArray("query")
		query, err := keyValues(entries)
		if err != nil {
			return err
		}
		return a.request(cmd, method, args[1], query, nil)
	}
	return cmd
}

func (a *app) operationsCommand() *cobra.Command {
	parent := &cobra.Command{Use: "operations", Short: "Discover operation IDs, parameters, and request schemas", Args: noArgs}
	var method, search string
	list := &cobra.Command{Use: "list", Short: "List available operations without API authentication", Args: noArgs, RunE: func(cmd *cobra.Command, args []string) error {
		results := make([]map[string]any, 0)
		for _, op := range a.operations {
			if method != "" && !strings.EqualFold(method, op.Method) {
				continue
			}
			if search != "" && !strings.Contains(strings.ToLower(op.ID+" "+op.Path+" "+op.Description), strings.ToLower(search)) {
				continue
			}
			results = append(results, map[string]any{"id": op.ID, "method": op.Method, "path": op.Path, "summary": op.Summary})
		}
		return renderValue(cmd.OutOrStdout(), a.config.GetString("output"), results)
	}}
	list.Flags().StringVar(&method, "method", "", "filter by HTTP method")
	list.Flags().StringVar(&search, "search", "", "search operation ID, path, or description")
	describe := &cobra.Command{Use: "describe OPERATION", Short: "Show parameters and resolved request-body schema", Args: exactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		op, err := a.find(args[0])
		if err != nil {
			return err
		}
		return writeJSON(cmd.OutOrStdout(), op)
	}}
	for _, op := range a.operations {
		describe.ValidArgs = append(describe.ValidArgs, op.ID)
	}
	parent.AddCommand(list, describe)
	return parent
}

func (a *app) addResources(root *cobra.Command) error {
	resources := []struct {
		name, short string
		actions     [][2]string
	}{
		{"orgs", "Organizations", [][2]string{{"list", "listOrganizations"}, {"get", "getOrganization"}}},
		{"projects", "Member projects", [][2]string{{"list", "listProjects"}, {"get", "getProject"}}},
		{"accounts", "AWS accounts", [][2]string{{"list", "listOrganizationAwsAccounts"}, {"get", "getAwsAccount"}}},
		{"users", "Organization users", [][2]string{{"list", "listOrganizationUsers"}, {"get", "getOrganizationUser"}}},
		{"invoices", "Invoices", [][2]string{{"list", "listInvoices"}, {"download", "downloadInvoice"}}},
		{"events", "RI/SP expiry schedule events", [][2]string{{"list", "listScheduleEvents"}, {"get", "getScheduleEvent"}}},
		{"invitations", "Organization invitations", [][2]string{{"list", "listInvitations"}}},
		{"billings", "Organization billing and usage", [][2]string{{"monthly", "listOrganizationMonthlyUsages"}, {"summary", "getOrganizationMonthlyUsageSummary"}, {"daily", "listOrganizationDailyUsages"}}},
	}
	me, err := a.resourceCommand("me", "getMe")
	if err != nil {
		return err
	}
	root.AddCommand(me)
	for _, resource := range resources {
		parent := &cobra.Command{Use: resource.name, Short: resource.short, Args: noArgs}
		for _, action := range resource.actions {
			cmd, err := a.resourceCommand(action[0], action[1])
			if err != nil {
				return err
			}
			parent.AddCommand(cmd)
		}
		root.AddCommand(parent)
	}
	return nil
}

func (a *app) resourceCommand(name, id string) (*cobra.Command, error) {
	op, err := a.find(id)
	if err != nil {
		return nil, err
	}
	cmd := &cobra.Command{Use: name, Short: op.Description, Args: noArgs}
	if cmd.Short == "" {
		cmd.Short = op.Summary
	}
	cmd.Long = op.Description + "\n\nOperation: " + op.ID + " (" + op.Method + " " + op.Path + ")"
	requestFlags(cmd)
	for _, p := range op.Parameters {
		flag := parameterFlag(p)
		if p.In == "path" && (flag == "org" || flag == "project") {
			continue
		}
		if cmd.Flags().Lookup(flag) != nil {
			return nil, fmt.Errorf("parameter flag collision for %s: %s", op.ID, flag)
		}
		help := p.Description
		if help == "" {
			help = p.Name
		}
		if p.Required {
			help += " (required)"
		}
		if len(p.Enum) > 0 {
			help += "; one of " + strings.Join(p.Enum, ", ")
		}
		if p.Type == "array" {
			cmd.Flags().StringArray(flag, nil, help+" (repeatable)")
		} else {
			cmd.Flags().String(flag, "", help)
		}
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		path, query, err := a.prepare(cmd, op, nil, true)
		if err != nil {
			return err
		}
		if name == "download" {
			file, _ := cmd.Flags().GetString("file")
			if file == "" {
				return usagef("download requires --file PATH (or --file - for stdout)")
			}
		}
		return a.request(cmd, op.Method, path, query, &op)
	}
	return cmd, nil
}

func parameterFlag(p catalog.Parameter) string {
	if p.In == "path" {
		switch p.Name {
		case "organizationId":
			return "org"
		case "projectId":
			return "project"
		case "awsAccountId":
			return "account"
		case "invoiceId":
			return "invoice"
		case "userId":
			return "user"
		case "scheduleEventId":
			return "event"
		}
	}
	var b strings.Builder
	for i, r := range p.Name {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func keyValues(entries []string) (url.Values, error) {
	values := make(url.Values)
	for _, entry := range entries {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || name == "" {
			return nil, usagef("expected NAME=VALUE")
		}
		values.Add(name, value)
	}
	return values, nil
}

func (a *app) prepare(cmd *cobra.Command, op catalog.Operation, pathEntries []string, named bool) (string, url.Values, error) {
	pathValues, err := keyValues(pathEntries)
	if err != nil {
		return "", nil, err
	}
	queryEntries, _ := cmd.Flags().GetStringArray("query")
	query, err := keyValues(queryEntries)
	if err != nil {
		return "", nil, err
	}
	allowedPath, allowedQuery := map[string]bool{}, map[string]bool{}
	path := op.Path
	for _, p := range op.Parameters {
		values := query
		if p.In == "path" {
			values = pathValues
			allowedPath[p.Name] = true
		} else if p.In == "query" {
			allowedQuery[p.Name] = true
		} else {
			continue
		}
		flag := parameterFlag(p)
		if named && cmd.Flags().Changed(flag) {
			if len(values[p.Name]) > 0 {
				return "", nil, usagef("%s supplied twice", p.Name)
			}
			if p.Type == "array" {
				items, _ := cmd.Flags().GetStringArray(flag)
				values[p.Name] = items
			} else {
				item, _ := cmd.Flags().GetString(flag)
				values.Set(p.Name, item)
			}
		}
		if p.In == "path" && len(values[p.Name]) == 0 && (p.Name == "organizationId" || p.Name == "projectId") {
			if value := a.config.GetString(flag); value != "" {
				values.Set(p.Name, value)
			}
		}
		items := values[p.Name]
		if p.Required && (len(items) == 0 || items[0] == "") {
			return "", nil, usagef("missing required %s parameter %s", p.In, p.Name)
		}
		if p.Type != "array" && len(items) > 1 {
			return "", nil, usagef("%s accepts one value", p.Name)
		}
		for _, item := range items {
			if err := validateParameter(p, item); err != nil {
				return "", nil, err
			}
		}
		if p.In == "path" && len(items) > 0 {
			if items[0] == "." || items[0] == ".." {
				return "", nil, usagef("invalid path parameter %s", p.Name)
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(items[0]))
		}
	}
	for name := range pathValues {
		if !allowedPath[name] {
			return "", nil, usagef("unknown path parameter %s", name)
		}
	}
	for name := range query {
		if !allowedQuery[name] {
			return "", nil, usagef("unknown query parameter %s", name)
		}
	}
	return path, query, nil
}

func validateParameter(p catalog.Parameter, value string) error {
	typ := p.Type
	if typ == "array" {
		typ = p.ItemType
	}
	switch typ {
	case "integer":
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return usagef("%s must be an integer", p.Name)
		}
	case "number":
		number, err := strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return usagef("%s must be a finite number", p.Name)
		}
	case "boolean":
		if value != "true" && value != "false" {
			return usagef("%s must be true or false", p.Name)
		}
	}
	if len(p.Enum) > 0 && !slices.Contains(p.Enum, value) {
		return usagef("invalid %s; allowed values: %s", p.Name, strings.Join(p.Enum, ", "))
	}
	// Pagination is string-typed in Swagger, but still must be positive.
	if p.In == "query" && (p.Name == "page" || p.Name == "size") {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return usagef("%s must be a positive integer", p.Name)
		}
	}
	return nil
}
