import { describe, expect, it } from "vitest";
import { incompleteMessage, type ImportJob } from "./import";

const job = (extraction: ImportJob["extraction"]): ImportJob => ({
  id: "job-1",
  org_id: "org-1",
  source: "upload",
  status: "completed",
  file_name: "statement.pdf",
  file_type: "pdf",
  total_parsed: 2,
  duplicates_found: 0,
  imported: 0,
  summary: null,
  ai_summary: null,
  anomalies: [],
  warnings: [],
  incomplete: true,
  extraction,
  error_code: null,
  confirmed: false,
  created_at: "2026-07-01T09:00:00Z",
  completed_at: "2026-07-01T09:01:00Z",
});

describe("incompleteMessage", () => {
  it("names the one part that was not read", () => {
    const message = incompleteMessage(
      job({
        parts_total: 3,
        parts_failed: 1,
        parts: [
          { index: 1, status: "read" },
          { index: 2, status: "failed" },
          { index: 3, status: "read" },
        ],
      }),
    );
    expect(message).toMatch(/^Part 2 of 3 could not be read/);
    expect(message).toContain("transactions are missing");
  });

  it("lists several parts that were not read", () => {
    const message = incompleteMessage(
      job({
        parts_total: 5,
        parts_failed: 3,
        parts: [
          { index: 1, status: "failed" },
          { index: 2, status: "read" },
          { index: 3, status: "failed" },
          { index: 4, status: "failed" },
          { index: 5, status: "read" },
        ],
      }),
    );
    expect(message).toMatch(/^Parts 1, 3 and 4 of 5 could not be read/);
  });

  it("falls back to the counts, then to a generic sentence", () => {
    expect(incompleteMessage(job({ parts_total: 3, parts_failed: 2 }))).toMatch(
      /^2 of 3 parts of this statement could not be read/,
    );
    expect(incompleteMessage(job(null))).toMatch(
      /^Part of this statement could not be read/,
    );
  });
});
