CREATE TABLE runtime_metric_samples (
    sampled_at_ms      INTEGER PRIMARY KEY,
    memory_rss_bytes   INTEGER NOT NULL CHECK (memory_rss_bytes >= 0),
    memory_heap_bytes  INTEGER NOT NULL CHECK (memory_heap_bytes >= 0),
    cpu_percent        REAL NOT NULL CHECK (cpu_percent >= 0 AND cpu_percent <= 100),
    gc_cycles          INTEGER NOT NULL CHECK (gc_cycles >= 0),
    gc_pause_ns        INTEGER NOT NULL CHECK (gc_pause_ns >= 0)
) STRICT;
