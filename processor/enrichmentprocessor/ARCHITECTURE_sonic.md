# Enrichment Processor Architecture

## Overview

The Enrichment Processor is a component of the OpenTelemetry Collector that enriches telemetry data (traces, metrics, and logs) by adding attributes from external data sources. It supports both resource-level and individual data point-level enrichment through configurable rules and multiple data source types.

## Architecture Principles

This processor follows clean architecture principles with clear separation of concerns, dependency inversion, and extensible design patterns.

### Key Design Principles

1. **Single Responsibility**: Each component has a focused, well-defined purpose
2. **Dependency Inversion**: High-level modules don't depend on low-level modules
3. **Interface Segregation**: Clean interfaces that define minimal contracts
4. **Open/Closed**: Components are open for extension but closed for modification
5. **Thread Safety**: All shared data structures are thread-safe

## High-Level Architecture

```mermaid
graph TB
    subgraph "OpenTelemetry Collector"
        subgraph "Enrichment Processor"
            EP[EnrichmentProcessor]
            DS[Data Sources]
            ER[Enrichment Rules]
            ES[Enrichment Store]
        end

        EP -->|enriches| T[Telemetry Data]
        DS -->|provides data| EP
        ER -->|defines mappings| EP
        ES -->|caches data| DS
    end

    subgraph "External Systems"
        HTTP[HTTP Endpoints]
        Files[Local Files]
    end

    DS -->|fetches from| HTTP
    DS -->|reads from| Files
```

## Component Architecture

### Core Components

```mermaid
classDiagram
    class EnrichmentProcessor {
        +config Config
        +logger Logger
        +dataSources map[string]DataSource
        +enrichAttributes(attributes, context)
        +createDataSource(config)
    }

    class DataSource {
        +Lookup(field, key) (row, index, error)
        +Start(ctx) error
        +Stop() error
    }

    class EnrichmentStore {
        +data [][]string
        +fieldIndex map[string]map[string]int
        +headerIndex map[string]int
        +SetAll(data, index, fields)
        +Get(field, value) (row, index, error)
    }

    class Config {
        +DataSources []DataSourceConfig
        +EnrichmentRules []EnrichmentRule
        +Validate() error
    }

    EnrichmentProcessor --> DataSource : uses
    DataSource --> EnrichmentStore : uses
    EnrichmentProcessor --> Config : configures
```

### Data Source Implementations

```mermaid
graph LR
    subgraph "Data Source Types"
        HTTP_DS[HTTP DataSource]
        FILE_DS[File DataSource]
    end

    subgraph "Data Formats"
        JSON[JSON Parser]
        CSV[CSV Parser]
    end

    subgraph "Refresh Mechanisms"
        HTTP_REFRESH[HTTP Polling]
        FILE_WATCH[File Change Detection]
    end

    HTTP_DS --> HTTP_REFRESH
    FILE_DS --> FILE_WATCH
    HTTP_DS --> JSON
    HTTP_DS --> CSV
    FILE_DS --> JSON
    FILE_DS --> CSV
```

## Data Flow Architecture

### Enrichment Process Flow

```mermaid
sequenceDiagram
    participant T as Telemetry Data
    participant EP as EnrichmentProcessor
    participant ER as EnrichmentRule
    participant DS as DataSource
    participant ES as EnrichmentStore

    T ->> EP: Process telemetry
    EP ->> EP: Extract lookup key from attributes
    EP ->> ER: Apply enrichment rule
    ER ->> DS: Lookup enrichment data
    DS ->> ES: Query cached data
    ES ->> DS: Return enrichment row
    DS ->> ER: Return enrichment data
    ER ->> EP: Apply field mappings
    EP ->> T: Add enriched attributes
```

### Data Source Refresh Flow

```mermaid
sequenceDiagram
    participant DS as DataSource
    participant HTTP as HTTP Endpoint
    participant FILE as File System
    participant PARSER as Data Parser
    participant ES as EnrichmentStore

    DS ->> DS: Start refresh ticker
    DS ->> HTTP: Fetch data (HTTP DS)
    DS ->> FILE: Read file (File DS)
    HTTP ->> DS: Return data
    FILE ->> DS: Return data
    DS ->> PARSER: Parse JSON/CSV
    PARSER ->> DS: Structured data + index
    DS ->> ES: Update cached data
```

## Configuration Architecture

### Configuration Structure

```mermaid
graph TD
    subgraph "Configuration"
        CFG[Config]
        DSC[DataSourceConfig]
        ERC[EnrichmentRule]
        FMC[FieldMapping]
    end

    subgraph "Data Source Configs"
        HTTP_CFG[HTTP Config]
        FILE_CFG[File Config]
    end

    CFG --> DSC
    CFG --> ERC
    ERC --> FMC
    DSC --> HTTP_CFG
    DSC --> FILE_CFG
```

## Why This Architecture is Clean and Good

### 1. **Clear Separation of Concerns**

The architecture cleanly separates different responsibilities:

- **EnrichmentProcessor**: Orchestrates the enrichment process
- **DataSource Interface**: Abstracts data retrieval mechanisms
- **EnrichmentStore**: Handles data storage and indexing
- **Configuration**: Defines the processor behavior

This separation makes each component focused and testable in isolation.

### 2. **Interface-Based Design (Dependency Inversion)**

```go
type DataSource interface {
    Lookup(lookupField, key string) (enrichmentRow []string, index map[string]int, err error)
    Start(ctx context.Context) error
    Stop() error
}
```

The `DataSource` interface allows:
- Easy addition of new data source types (database, Redis, etc.)
- Mock implementations for testing
- Different refresh strategies per data source type
- Clean abstraction between data retrieval and processing logic

### 3. **Thread-Safe Data Management**

The `EnrichmentStore` uses proper synchronization:

```go
type EnrichmentStore struct {
    data        [][]string
    fieldIndex  map[string]map[string]int
    headerIndex map[string]int
    mutex       sync.RWMutex  // Thread-safe operations
}
```

Benefits:
- Safe concurrent access from multiple goroutines
- Efficient read-heavy operations with RWMutex
- Atomic data updates during refresh operations

### 4. **Extensible Data Source Pattern**

The factory pattern for data sources allows easy extension:

```go
func (ep *enrichmentProcessor) createDataSource(config DataSourceConfig) (DataSource, error) {
    switch config.Type {
    case "http":
        return NewHTTPDataSource(*config.HTTP, ep.logger, indexFields), nil
    case "file":
        return NewFileDataSource(*config.File, ep.logger, indexFields), nil
    }
}
```

### 5. **Efficient Data Indexing Strategy**

The store creates optimized indexes for fast lookups:

```go
// Only index fields that are actually used in enrichment rules
for _, field := range indexFields {
    if field == "" {
        continue
    }
    // Create field-specific lookup indexes
    es.fieldIndex[field] = make(map[string]int)
}
```

Benefits:
- O(1) lookup performance for enrichment operations
- Memory-efficient: only indexes necessary fields
- Handles duplicate keys gracefully (last-wins strategy)

### 6. **Robust Error Handling and Resilience**

The architecture includes comprehensive error handling:

- **Graceful Degradation**: Failed rules don't stop processing
- **Detailed Logging**: Debug and error information for troubleshooting
- **Validation**: Configuration validation at startup
- **Resource Management**: Proper cleanup in shutdown methods

### 7. **Performance Optimizations**

- **Periodic Refresh**: Configurable refresh intervals balance freshness vs. load
- **File Change Detection**: Only reloads files when modified
- **In-Memory Caching**: Fast lookups without external calls during enrichment
- **Lazy Loading**: Data sources only load when actually used

### 8. **Clean Configuration Design**

The configuration follows OpenTelemetry collector patterns:

- **Structured Configuration**: Clear hierarchy with validation
- **Default Values**: Sensible defaults for optional fields
- **Type Safety**: Compile-time type checking
- **Documentation**: Self-documenting configuration structure

## Architectural Benefits for Operations

### Scalability
- **Horizontal Scaling**: Stateless processor design
- **Memory Efficiency**: Configurable refresh intervals and data retention
- **Resource Management**: Proper goroutine lifecycle management

### Observability
- **Rich Logging**: Debug information for troubleshooting
- **Metrics Integration**: Built on OpenTelemetry collector metrics
- **Health Checks**: Data source health monitoring

### Maintainability
- **Testability**: Interface-based design enables mocking
- **Extensibility**: Easy to add new data source types
- **Code Organization**: Clear package structure and naming conventions

## Future Extension Points

The architecture provides several extension points:

1. **New Data Sources**: Database, Redis, gRPC services
2. **Additional Formats**: YAML, XML, Protocol Buffers
3. **Advanced Lookup Strategies**: Fuzzy matching, regex patterns
4. **Caching Layers**: Redis, in-memory LRU caches
5. **Authentication**: OAuth, API keys for HTTP sources

This clean architecture ensures the processor can evolve to meet future requirements while maintaining its core design principles.