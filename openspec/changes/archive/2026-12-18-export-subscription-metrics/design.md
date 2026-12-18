# Design

Use the Hub’s existing OTLP reader and current sink credentials. Auto sends subscription gauges only when the enabled sink has a metrics URL. Explicit off is authoritative. Basic and detailed retain the existing traffic behavior. A bounded read-only SQLite snapshot gathers approved subscriptions independently of the web view and collector polling.

Series use opaque domain-separated account and allowance identifiers and a closed attribute vocabulary. An authorized administrator can match the IDs in account Details and the API when export is active. The raw names and credentials stay outside the usage gauge labels. Preserve reading times, reset boundaries and the distinction between an observed value, a native report and a conditional estimate. History retention belongs to the receiver.
