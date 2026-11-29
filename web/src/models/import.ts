/**
 * Import pipeline entities — docs/data-model.md §1 (IMPORT_JOB,
 * IMPORTED_TRANSACTION) + §6.1 (source provenance), flows/import.md.
 */

import type { Anomaly, TxnDirection } from "./transaction";

export type ImportJobStatus = "processing" | "completed" | "failed";
export type ImportSource = "upload" | "bank_sync";
export type ImportFileType = "csv" | "pdf" | "image";

export interface ImportJobSummary {
  total_income: number;
  total_expense: number;
  net: number;
  by_category: Record<string, number>;
}

/** How a statement read in parts came out, part by part. */
export interface ImportExtraction {
  parts_total: number;
  parts_failed: number;
  parts?: { index: number; status: "read" | "failed" }[];
}

export interface ImportJob {
  id: string;
  org_id: string;
  source: ImportSource;
  status: ImportJobStatus;
  file_name: string | null;
  file_type: ImportFileType | null;
  total_parsed: number;
  duplicates_found: number;
  imported: number;
  summary: ImportJobSummary | null;
  /** LLM narrative. */
  ai_summary: string | null;
  anomalies: Anomaly[];
  /** Partial-extraction notices, surfaced as a review banner. */
  warnings: string[];
  /**
   * Part of the statement could not be read, so the staged rows are not the
   * whole statement. Confirming needs the person's explicit acceptance.
   */
  incomplete: boolean;
  /** Present when the statement was read in parts. */
  extraction: ImportExtraction | null;
  /** Failure-taxonomy code when status = failed (flows/import.md §3). */
  error_code: string | null;
  confirmed: boolean;
  created_at: string;
  completed_at: string | null;
}

export interface StagedTransaction {
  id: string;
  job_id: string;
  description: string;
  amount: number;
  direction: TxnDirection;
  /** AI-assigned, user-correctable (category id). */
  category_id: string;
  /** True until a human confirms the category (MI-4 ✨ clear). */
  ai_categorized: boolean;
  is_duplicate: boolean;
  /** User re-included a flagged duplicate (flows/import.md §4). */
  include_duplicate: boolean;
  txn_date: string;
  /** 1-based statement part the row was read from; null without parts. */
  source_part: number | null;
}

const joinParts = (parts: number[]): string =>
  parts.length < 3
    ? parts.join(" and ")
    : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;

/**
 * Review wording for an incomplete import, naming the parts that were not
 * read when the extraction says which.
 */
export const incompleteMessage = (job: ImportJob): string => {
  const extraction = job.extraction;
  const failed =
    extraction?.parts?.filter((part) => part.status === "failed") ?? [];
  const total = extraction?.parts_total;
  let what = "Part of this statement";
  if (failed.length > 0 && total) {
    what = `${failed.length === 1 ? "Part" : "Parts"} ${joinParts(
      failed.map((part) => part.index),
    )} of ${total}`;
  } else if (extraction && extraction.parts_failed > 0 && total) {
    what = `${extraction.parts_failed} of ${total} parts of this statement`;
  }
  return `${what} could not be read, so transactions are missing from this review. Upload the statement again, or accept that they are missing to import the rest.`;
};
