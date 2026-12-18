## Why

Operators want a history of per-allowance consumption and forecasts in their existing metrics backend. The Hub already computes these values, but the traffic metrics omit them.

## What Changes

- On a configured OpenTelemetry sink, publish the Hub's measured and conditional subscription metrics on the normal periodic export. Keep explicit metrics off effective.
- Use an automatic default for subscription metrics only. Retain the meanings of traffic and compliance controls.
- Preserve accounting provenance through stable Hub-specific opaque identifiers, known units, actual measurement ages, elapsed periods and horizon labels.

## Capabilities

### Modified Capabilities

- `observability` supplies the metric series and export controls.
- `hub-usage` supplies the account/window projection without making a provider request.

## Impact

Hub only, with the current sink destination, trust, exporter and lifecycle. No raw Worker identity, names, profiles, credentials, command or session text as series labels. Long-term storage remains the configured metrics backend's responsibility.
