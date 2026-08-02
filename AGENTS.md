# Provider Development

All new HTTP-based notification providers must honor the global outbound proxy setting. During registration in `internal/providers/builtin`, pass the configured `outbound.Policy` with its `ProxyURL` to the provider; do not create a direct `http.Client` that bypasses it. Preserve each provider's existing destination-validation policy. Non-HTTP protocols, such as SMTP, do not use the HTTP proxy.
