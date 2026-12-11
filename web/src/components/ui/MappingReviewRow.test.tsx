import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { BALANCE_SHEET_KEYS } from "@/models/registry/line-items";
import type { MappingRow } from "@/models";
import MappingReviewRow from "./MappingReviewRow";

const row = (state: MappingRow["state"]): MappingRow => ({
  line_item_id: "li-1",
  source_label: "Cash at bank and in hand",
  canonical_key: state === "unmapped" ? null : "cash_and_equivalents",
  amount: 1250000,
  confidence: state === "suggested" ? 0.92 : null,
  state,
});

describe("MappingReviewRow (design.md §8.2b, B6)", () => {
  it("key re-mapping goes through the searchable registry combobox", async () => {
    const onKeyChange = vi.fn();
    render(
      <MappingReviewRow
        row={row("unmapped")}
        keyOptions={BALANCE_SHEET_KEYS}
        onKeyChange={onKeyChange}
      />,
    );
    await userEvent.click(screen.getByRole("combobox"));
    await userEvent.click(
      screen.getByRole("option", { name: "cash_and_equivalents" }),
    );
    expect(onKeyChange).toHaveBeenCalledWith("cash_and_equivalents");
  });

  it("confirm CTA appears only for suggested rows", async () => {
    const onConfirm = vi.fn();
    const { rerender } = render(
      <MappingReviewRow
        row={row("suggested")}
        keyOptions={BALANCE_SHEET_KEYS}
        onConfirm={onConfirm}
      />,
    );
    await userEvent.click(screen.getByRole("button", { name: "Confirm" }));
    expect(onConfirm).toHaveBeenCalled();
    rerender(
      <MappingReviewRow
        row={row("confirmed")}
        keyOptions={BALANCE_SHEET_KEYS}
        onConfirm={onConfirm}
      />,
    );
    expect(
      screen.queryByRole("button", { name: "Confirm" }),
    ).not.toBeInTheDocument();
  });
});
