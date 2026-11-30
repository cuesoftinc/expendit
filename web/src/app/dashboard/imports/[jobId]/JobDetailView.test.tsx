import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ImportJob, StagedTransaction } from "@/models";
import { JobDetailView } from "./JobDetailView";

const push = vi.fn();
const confirm = vi.fn();
let activeJob: ImportJob | null = null;
let staged: StagedTransaction[] = [];

vi.mock("next/navigation", () => ({
  useRouter: () => ({ push }),
  useParams: () => ({ jobId: "job-1" }),
}));

vi.mock("@/controllers", () => ({
  useOrg: () => ({ activeOrgId: "org-1" }),
  useCategoriesController: () => ({ items: [] }),
  useImportsController: () => ({
    activeJob,
    staged,
    openJob: vi.fn().mockResolvedValue({ job: activeJob }),
    pollJob: vi.fn(),
    confirm,
    discard: vi.fn(),
    correctCategory: vi.fn(),
    setIncludeDuplicate: vi.fn(),
  }),
}));

const job = (overrides: Partial<ImportJob> = {}): ImportJob => ({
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
  incomplete: false,
  extraction: null,
  error_code: null,
  confirmed: false,
  created_at: "2026-07-01T09:00:00Z",
  completed_at: "2026-07-01T09:01:00Z",
  ...overrides,
});

const row = (id: string, part: number | null): StagedTransaction => ({
  id,
  job_id: "job-1",
  description: `Row ${id}`,
  amount: 4500,
  direction: "expense",
  category_id: "cat-1",
  ai_categorized: false,
  is_duplicate: false,
  include_duplicate: false,
  txn_date: "2026-07-02",
  source_part: part,
});

const incompleteJob = () =>
  job({
    incomplete: true,
    extraction: {
      parts_total: 3,
      parts_failed: 1,
      parts: [
        { index: 1, status: "read" },
        { index: 2, status: "failed" },
        { index: 3, status: "read" },
      ],
    },
  });

describe("JobDetailView review of an incomplete import", () => {
  beforeEach(() => {
    push.mockReset();
    confirm.mockReset().mockResolvedValue({ imported: 2, discarded: 0 });
    staged = [row("a", 1), row("b", 3)];
  });

  it("says which part is missing and holds the import until it is accepted", async () => {
    activeJob = incompleteJob();
    render(<JobDetailView />);

    expect(screen.getByText("Incomplete import.")).toBeInTheDocument();
    expect(
      screen.getByText(/Part 2 of 3 could not be read/),
    ).toBeInTheDocument();
    const commit = screen.getByRole("button", { name: "Import 2 Anyway" });
    expect(commit).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Import 2" })).toBeNull();

    await userEvent.click(commit);
    expect(confirm).not.toHaveBeenCalled();

    await userEvent.click(
      screen.getByRole("checkbox", {
        name: "I understand transactions are missing",
      }),
    );
    await userEvent.click(
      screen.getByRole("button", { name: "Import 2 Anyway" }),
    );
    await waitFor(() => expect(confirm).toHaveBeenCalledWith("job-1", true));
  });

  it("offers to upload the statement again", async () => {
    activeJob = incompleteJob();
    render(<JobDetailView />);
    await userEvent.click(screen.getByRole("button", { name: "Upload Again" }));
    expect(push).toHaveBeenCalledWith("/dashboard/imports?upload=1");
  });

  it("a complete import confirms in one click, without the acceptance", async () => {
    activeJob = job();
    render(<JobDetailView />);

    expect(screen.queryByText("Incomplete import.")).toBeNull();
    expect(screen.queryByRole("checkbox", { name: /I understand/ })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Import 2" }));
    await waitFor(() => expect(confirm).toHaveBeenCalledWith("job-1", false));
  });
});
