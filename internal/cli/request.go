package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/digglife/cmapi-go"
	"github.com/digglife/cmcli/internal/catalog"
	"github.com/spf13/cobra"
)

const maxBodyBytes = 8 * 1024 * 1024
const maxResponseBytes = 32 * 1024 * 1024

func (a *app) request(cmd *cobra.Command, method, path string, query url.Values, op *catalog.Operation) error {
	yes, _ := cmd.Flags().GetBool("yes")
	if method != "GET" && method != "HEAD" && method != "OPTIONS" && !yes {
		return usagef("%s may change server state; pass --yes to confirm", method)
	}
	all, _ := cmd.Flags().GetBool("all")
	maxPages, _ := cmd.Flags().GetInt("max-pages")
	if maxPages < 1 {
		return usagef("max-pages must be positive")
	}
	if all {
		paged := false
		if op != nil {
			for _, p := range op.Parameters {
				if p.In == "query" && p.Name == "page" {
					paged = true
				}
			}
		}
		if method != "GET" || !paged {
			return usagef("--all requires a cataloged paged GET operation")
		}
	}
	body, contentType, err := readBody(cmd, op)
	if err != nil {
		return err
	}
	file, _ := cmd.Flags().GetString("file")
	if file != "" && file != "-" {
		if _, err := os.Lstat(file); err == nil {
			return usagef("output file already exists")
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect output file: %w", err)
		}
		// Preflight the parent directory before sending the request. For a
		// write operation, discovering an unwritable output path only after
		// the server has applied the change would lose the response.
		parent := filepath.Dir(file)
		info, err := os.Stat(parent)
		if err != nil {
			return usagef("output directory %q is not usable: %v", parent, err)
		}
		if !info.IsDir() {
			return usagef("output directory %q is not a directory", parent)
		}
	}
	streaming := !all && (file != "" || a.config.GetString("output") == "raw")
	client, err := a.client(streaming)
	if err != nil {
		return err
	}
	target, err := requestURL(a.config.GetString("base-url"), path, query)
	if err != nil {
		return err
	}
	if all {
		return a.allPages(cmd, client, target, maxPages, file)
	}
	req, err := http.NewRequestWithContext(cmd.Context(), method, target.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if file != "" {
		return saveResponse(cmd, file, resp.Body)
	}
	format := a.config.GetString("output")
	if format == "raw" {
		_, err := io.Copy(cmd.OutOrStdout(), resp.Body)
		return err
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media != "" && media != "application/json" && !strings.HasSuffix(media, "+json") {
		return usagef("non-JSON response (%s); use --file PATH or --output raw", media)
	}
	data, err := readLimited(resp.Body, maxResponseBytes)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	value, err := decodeJSON(data)
	if err != nil {
		return fmt.Errorf("decode response JSON (use --output raw for other formats): %w", err)
	}
	return renderValue(cmd.OutOrStdout(), format, value)
}

func readBody(cmd *cobra.Command, op *catalog.Operation) ([]byte, string, error) {
	supplied := cmd.Flags().Changed("data")
	if op != nil && op.Body != nil && op.Body.Required && !supplied {
		return nil, "", usagef("operation requires --data JSON, @FILE, or @-")
	}
	if op != nil && op.Body == nil && supplied {
		return nil, "", usagef("operation does not accept a request body")
	}
	if !supplied {
		return nil, "", nil
	}
	value, _ := cmd.Flags().GetString("data")
	contentType, _ := cmd.Flags().GetString("content-type")
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, "", usagef("invalid content-type")
	}
	var data []byte
	if value == "-" || value == "@-" {
		data, err = readLimited(cmd.InOrStdin(), maxBodyBytes)
	} else if file, ok := strings.CutPrefix(value, "@"); ok {
		var reader *os.File
		reader, err = os.Open(file)
		if err == nil {
			data, err = readLimited(reader, maxBodyBytes)
			err = errors.Join(err, reader.Close())
		}
	} else {
		data = []byte(value)
		if len(data) > maxBodyBytes {
			err = usagef("request body exceeds %d bytes", maxBodyBytes)
		}
	}
	if err != nil {
		return nil, "", fmt.Errorf("read request body: %w", err)
	}
	if (media == "application/json" || strings.HasSuffix(media, "+json")) && !json.Valid(data) {
		return nil, "", usagef("request body must be valid JSON")
	}
	if op != nil && op.Body != nil {
		allowed := false
		for _, typ := range op.Body.ContentTypes {
			if typ == media || typ == "*/*" {
				allowed = true
			}
		}
		if !allowed {
			return nil, "", usagef("content-type must be one of %s", strings.Join(op.Body.ContentTypes, ", "))
		}
	}
	return data, contentType, nil
}

func requestURL(base, path string, query url.Values) (*url.URL, error) {
	relative, err := url.Parse(path)
	if err != nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || relative.IsAbs() || relative.Host != "" || relative.Fragment != "" {
		return nil, usagef("path must be relative to the server and begin with a single '/'")
	}
	for part := range strings.SplitSeq(relative.Path, "/") {
		if part == "." || part == ".." {
			return nil, usagef("dot segments are not allowed in API paths")
		}
	}
	values, err := url.ParseQuery(relative.RawQuery)
	if err != nil {
		return nil, usagef("invalid query string")
	}
	for key, items := range query {
		for _, item := range items {
			values.Add(key, item)
		}
	}
	target, err := url.Parse(strings.TrimRight(base, "/") + relative.EscapedPath())
	if err != nil {
		return nil, usagef("invalid request URL")
	}
	target.RawQuery = values.Encode()
	return target, nil
}

func readLimited(reader io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("body exceeds %d bytes", limit)
	}
	return data, nil
}

func (a *app) allPages(cmd *cobra.Command, client *cmapi.Client, target *url.URL, maxPages int, file string) error {
	values := target.Query()
	page := 1
	if value := values.Get("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 1 {
			return usagef("page must be a positive integer")
		}
	}
	content := make([]any, 0)
	bytesRead := 0
	fetched := 0
	for {
		if fetched == maxPages {
			return fmt.Errorf("pagination exceeds --max-pages=%d; no output written", maxPages)
		}
		values.Set("page", strconv.Itoa(page))
		target.RawQuery = values.Encode()
		req, err := http.NewRequestWithContext(cmd.Context(), "GET", target.String(), nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		data, readErr := readLimited(resp.Body, maxResponseBytes-bytesRead)
		err = errors.Join(readErr, resp.Body.Close())
		if err != nil {
			return fmt.Errorf("read page: %w", err)
		}
		bytesRead += len(data)
		value, err := decodeJSON(data)
		if err != nil {
			return fmt.Errorf("decode page: %w", err)
		}
		object, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("expected paged response object")
		}
		items, ok := object["content"].([]any)
		if !ok {
			return fmt.Errorf("paged response missing content array")
		}
		metadata, ok := object["page"].(map[string]any)
		if !ok {
			return fmt.Errorf("paged response missing page metadata")
		}
		number, ok := metadata["totalPages"].(json.Number)
		if !ok {
			return fmt.Errorf("paged response missing totalPages")
		}
		total, err := strconv.Atoi(string(number))
		if err != nil || total < 0 {
			return fmt.Errorf("invalid totalPages")
		}
		// Fail fast: totalPages is known from the first response, so do not
		// fetch up to --max-pages pages only to discard everything.
		if remaining := total - page + 1; remaining > maxPages-fetched {
			return fmt.Errorf("pagination needs %d more pages, exceeding --max-pages=%d; no output written", remaining, maxPages)
		}
		content = append(content, items...)
		fetched++
		if page >= total {
			break
		}
		page++
	}
	value := map[string]any{"content": content, "pagesFetched": fetched}
	if file != "" {
		var buffer bytes.Buffer
		if err := writeJSON(&buffer, value); err != nil {
			return err
		}
		return saveResponse(cmd, file, &buffer)
	}
	return renderValue(cmd.OutOrStdout(), a.config.GetString("output"), value)
}

func saveResponse(cmd *cobra.Command, path string, reader io.Reader) error {
	if path == "-" {
		_, err := io.Copy(cmd.OutOrStdout(), reader)
		return err
	}
	// Never overwrite files or follow existing symlinks. Sensitive downloads are
	// owner-readable only. Failed or cancelled downloads do not leave partial data.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	_, copyErr := io.Copy(file, reader)
	err = errors.Join(copyErr, file.Close())
	if err != nil {
		removeErr := os.Remove(path)
		return errors.Join(fmt.Errorf("save response: %w", err), removeErr)
	}
	return nil
}
