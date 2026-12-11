import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { FinStatement } from "@/models";
import { ApiError, statementsRepo } from "@/models/repositories";
import { StatementDetailView } from "./StatementDetailView";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn() }),
  useParams: () => ({ id: "statement-1" }),
}));
vi.mock("@/controllers", async () => ({
  ...(await import("@/controllers/use-statements")),
  useOrg: () => ({ activeOrgId: "org-1" }),
  useReportsController: () => ({}),
}));

const staged: FinStatement = {
  id: "statement-1",
  org_id: "org-1",
  kind: "income_statement",
  period: "FY2025",
  currency: "NGN",
  source_file_type: "manual",
  mapping_status: "staged",
  superseded_by: null,
  mapping_warnings: [],
  created_at: "2026-01-01",
  confirmed_at: null,
};
const confirmed = { ...staged, mapping_status: "confirmed" as const };

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(statementsRepo, "list").mockResolvedValue({ items: [staged] });
  vi.spyOn(statementsRepo, "mapping").mockResolvedValue({
    statement: staged,
    line_items: [],
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

async function openAndConfirm() {
  const view = render(<StatementDetailView />);
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  fireEvent.click(screen.getByRole("button", { name: "Confirm mapping" }));
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  return view;
}

it("shows checking edits while pending and retries confirmation until it succeeds", async () => {
  const confirm = vi
    .spyOn(statementsRepo, "confirm")
    .mockRejectedValueOnce(
      new ApiError(409, "validation_pending", "Still validating"),
    )
    .mockResolvedValue(confirmed);
  const view = await openAndConfirm();
  expect(screen.getByText(/Checking your edits/)).toBeVisible();
  expect(
    screen.getByRole("button", { name: "Confirm mapping" }),
  ).toBeDisabled();
  vi.mocked(statementsRepo.mapping).mockResolvedValue({
    statement: confirmed,
    line_items: [],
  });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2000);
  });
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(screen.queryByText(/Checking your edits/)).not.toBeInTheDocument();
  expect(
    screen.getByRole("button", { name: "Export to report" }),
  ).toBeVisible();
  view.unmount();
});

it("stops retrying and displays an identity error when validation fails", async () => {
  const confirm = vi
    .spyOn(statementsRepo, "confirm")
    .mockRejectedValueOnce(
      new ApiError(409, "validation_pending", "Still validating"),
    )
    .mockRejectedValueOnce(
      new ApiError(422, "mapping_identity_violation", "Check totals"),
    );
  const view = await openAndConfirm();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(4000);
  });
  expect(confirm).toHaveBeenCalledTimes(2);
  expect(screen.getByText("Identity check failed: Check totals")).toBeVisible();
  expect(screen.getByRole("button", { name: "Confirm mapping" })).toBeEnabled();
  view.unmount();
});

it("cancels pending retries when the user leaves the statement", async () => {
  const confirm = vi
    .spyOn(statementsRepo, "confirm")
    .mockRejectedValue(
      new ApiError(409, "validation_pending", "Still validating"),
    );
  const view = await openAndConfirm();
  view.unmount();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000);
  });
  expect(confirm).toHaveBeenCalledOnce();
});
