import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import Inspector from "./Inspector";

describe("Inspector (design.md §8.2, MI-11)", () => {
  it("ESC closes (MI-11)", async () => {
    const onClose = vi.fn();
    render(
      <Inspector open onClose={onClose} title="Record">
        body
      </Inspector>,
    );
    await userEvent.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalled();
  });

  it("overlay click closes", async () => {
    const onClose = vi.fn();
    render(
      <Inspector open onClose={onClose} title="Record">
        body
      </Inspector>,
    );
    await userEvent.click(screen.getByTestId("inspector-overlay"));
    expect(onClose).toHaveBeenCalled();
  });
});
