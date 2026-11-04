package report

import _ "embed"

// AgentReportSchema is the JSON Schema of AgentReport.
//
//go:embed schema/agent-report.schema.json
var AgentReportSchema []byte

// RecordSchema is the JSON Schema of Record.
//
//go:embed schema/run-record.schema.json
var RecordSchema []byte
