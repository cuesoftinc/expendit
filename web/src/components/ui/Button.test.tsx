import { describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import Button from "./Button";

describe("Button (design.md §8.2)", () => {
  it("loading state disables and shows the spinner", () => {
    render(<Button loading>Save</Button>);
    expect(screen.getByRole("button")).toBeDisabled();
    expect(screen.getByRole("button")).toHaveAttribute("aria-busy", "true");
    expect(screen.getByTestId("button-spinner")).toBeInTheDocument();
  });

  it("MI-15: danger-armed counts down before it can fire", () => {
    vi.useFakeTimers();
    const onClick = vi.fn();
    render(
      <Button kind="danger-armed" armedSeconds={2} onClick={onClick}>
        Purge
      </Button>,
    );
    const button = screen.getByRole("button");
    expect(button).toBeDisabled();
    // Figma countdown pill reads "2s", not "(2)".
    expect(screen.getByTestId("button-countdown")).toHaveTextContent("2s");
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId("button-countdown")).toHaveTextContent("1s");
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByTestId("button-countdown")).not.toBeInTheDocument();
    expect(button).toBeEnabled();
    vi.useRealTimers();
  });

  it("fires onClick when enabled", async () => {
    const onClick = vi.fn();
    render(<Button onClick={onClick}>Go</Button>);
    await userEvent.click(screen.getByRole("button"));
    expect(onClick).toHaveBeenCalledTimes(1);
  });
});
