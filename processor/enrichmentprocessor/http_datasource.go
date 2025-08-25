// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package enrichmentprocessor // import "github.com/open-telemetry/opentelemetry-collector-contrib/processor/enrichmentprocessor"

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"
)

// HTTPDataSource implements DataSource for HTTP endpoints
// Supports both JSON and CSV data formats with automatic format detection
type HTTPDataSource struct {
	config     HTTPDataSourceConfig
	client     *http.Client
	store      *EnrichmentStore
	logger     *zap.Logger
	cancel     context.CancelFunc
	indexField []string
}

// NewHTTPDataSource creates a new HTTP data source with the given configuration
func NewHTTPDataSource(config HTTPDataSourceConfig, logger *zap.Logger, indexField []string) *HTTPDataSource {
	return &HTTPDataSource{
		config: config,
		client: &http.Client{
			Timeout: config.Timeout,
		},
		store:      newEnrichmentStore(),
		logger:     logger,
		indexField: indexField,
	}
}

// Start starts the HTTP data source with initial load and periodic refresh
func (h *HTTPDataSource) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	h.cancel = cancel

	// Initial load
	if err := h.refresh(ctx); err != nil {
		return fmt.Errorf("failed to load initial data: %w", err)
	}

	// Start periodic refresh
	go func() {
		ticker := time.NewTicker(h.config.RefreshInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := h.refresh(ctx); err != nil {
					h.logger.Error("Failed to refresh HTTP data source", zap.Error(err))
				}
			}
		}
	}()

	return nil
}

// Stop stops the HTTP data source and cancels any ongoing operations
func (h *HTTPDataSource) Stop() error {
	if h.cancel != nil {
		h.cancel()
	}
	return nil
}

// Lookup performs a lookup for the given key using the underlying enrichment store
func (h *HTTPDataSource) Lookup(lookupField, key string) (enrichmentRow []string, index map[string]int, err error) {
	return h.store.Get(lookupField, key)
}

// refresh refreshes the HTTP data source by fetching and parsing new data
func (h *HTTPDataSource) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.config.URL, http.NoBody)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	// Add configured headers
	for key, value := range h.config.Headers {
		req.Header.Set(key, value)
	}

	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP request failed with status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	// Determine format and parse data
	format := h.determineFormat(resp.Header.Get("Content-Type"))
	if format == "" {
		return fmt.Errorf("unable to determine data format from Content-Type header: %s. Please specify format explicitly in configuration", resp.Header.Get("Content-Type"))
	}

	var processedData [][]string
	var index map[string]int

	switch strings.ToLower(format) {
	case "csv":
		processedData, index, err = parseCSVData(body)
	case "json":
		processedData, index, err = parseJSONData(body)
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}

	if err != nil {
		return fmt.Errorf("failed to parse %s data: %w", format, err)
	}

	h.store.SetAll(processedData, index, h.indexField)
	h.logger.Info("Refreshed HTTP data source",
		zap.String("url", h.config.URL),
		zap.String("format", format),
		zap.Int("rows", len(processedData)))

	return nil
}

// determineFormat determines the data format from HTTP Content-Type header or config
func (h *HTTPDataSource) determineFormat(contentType string) string {
	// Use explicit format if specified in config
	if h.config.Format != "" {
		return h.config.Format
	}

	// Auto-detect from Content-Type header
	contentType = strings.ToLower(contentType)
	if strings.Contains(contentType, "text/csv") || strings.Contains(contentType, "application/csv") {
		return "csv"
	}
	if strings.Contains(contentType, "application/json") || strings.Contains(contentType, "text/json") {
		return "json"
	}

	return ""
}

// parseJSONData parses JSON data and creates a lookup structure
// Expected format: Array of objects where each object represents a row
func parseJSONData(data []byte) ([][]string, map[string]int, error) {
	var jsonData any
	if err := json.Unmarshal(data, &jsonData); err != nil {
		return nil, nil, fmt.Errorf("invalid JSON: %w", err)
	}

	dataArray, ok := jsonData.([]any)
	if !ok {
		return nil, nil, errors.New("JSON must be an array of objects")
	}

	if len(dataArray) == 0 {
		return nil, nil, errors.New("JSON array cannot be empty")
	}

	// Collect all unique keys to build header mapping
	allKeys := make(map[string]bool)
	for _, item := range dataArray {
		itemMap, ok := item.(map[string]any)
		if !ok {
			return nil, nil, errors.New("all items in JSON array must be objects")
		}

		for key := range itemMap {
			allKeys[key] = true
		}
	}

	// Create header index mapping
	index := make(map[string]int)
	i := 0
	for key := range allKeys {
		index[key] = i
		i++
	}

	// Convert JSON objects to row format
	var rows [][]string
	for _, item := range dataArray {
		itemMap := item.(map[string]any) // Safe cast as validated above
		row := make([]string, len(index))
		
		for colName, colIndex := range index {
			if value, exists := itemMap[colName]; exists {
				row[colIndex] = fmt.Sprintf("%v", value)
			} else {
				row[colIndex] = "" // Empty string for missing values
			}
		}
		rows = append(rows, row)
	}

	return rows, index, nil
}

// parseCSVData parses CSV data and creates a lookup structure
// Requires header row and consistent column count
func parseCSVData(data []byte) ([][]string, map[string]int, error) {
	csvReader := csv.NewReader(strings.NewReader(string(data)))
	records, err := csvReader.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("invalid CSV: %w", err)
	}

	if len(records) < 2 {
		return nil, nil, errors.New("CSV file must have at least 2 rows (header + data)")
	}

	headers := records[0]
	index := make(map[string]int)

	// Build header index mapping
	for i, header := range headers {
		index[header] = i
	}

	// Return data rows (excluding header)
	dataRows := records[1:]

	return dataRows, index, nil
}