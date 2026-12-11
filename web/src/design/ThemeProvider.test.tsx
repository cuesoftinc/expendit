// Theme provider — tri-state contract (ratified 2026-07-20): preference
// light | dark | system persisted at expendit.theme (key absent = dark,
// the design default; "system" stored explicitly); data-theme always
// carries the RESOLVED theme; system tracks prefers-color-scheme live via
// a matchMedia listener.
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { THEME_STORAGE_KEY, ThemeProvider, useTheme } from "./ThemeProvider";

function Probe() {
  const { preference, resolvedTheme, setPreference } = useTheme();
  return (
    <div>
      <span data-testid="pref">{preference}</span>
      <span data-testid="resolved">{resolvedTheme}</span>
      <button onClick={() => setPreference("dark")}>dark</button>
      <button onClick={() => setPreference("light")}>light</button>
      <button onClick={() => setPreference("system")}>system</button>
    </div>
  );
}

// matchMedia stand-in installed before the first render in this file so the
// provider binds to it.
let systemMatches = false;
const changeListeners = new Set<() => void>();
beforeAll(() => {
  window.matchMedia = ((query: string) => ({
    get matches() {
      return systemMatches;
    },
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: (_: string, cb: () => void) => changeListeners.add(cb),
    removeEventListener: (_: string, cb: () => void) =>
      changeListeners.delete(cb),
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
  systemMatches = false;
});

describe("ThemeProvider", () => {
  it("defaults to dark (the design default) when no key is stored", () => {
    render(
      <ThemeProvider>
        <Probe />
      </ThemeProvider>,
    );
    expect(screen.getByTestId("pref")).toHaveTextContent("dark");
    expect(screen.getByTestId("resolved")).toHaveTextContent("dark");
  });

  it("manual dark override applies the resolved attribute and persists", async () => {
    render(
      <ThemeProvider>
        <Probe />
      </ThemeProvider>,
    );
    await userEvent.click(screen.getByRole("button", { name: "dark" }));
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(screen.getByTestId("resolved")).toHaveTextContent("dark");
  });

  it("keeps working when storage is blocked (in-memory fallback, Codex round 3)", async () => {
    const setSpy = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new Error("blocked");
      });
    const getSpy = vi
      .spyOn(Storage.prototype, "getItem")
      .mockImplementation(() => {
        throw new Error("blocked");
      });
    try {
      render(
        <ThemeProvider>
          <Probe />
        </ThemeProvider>,
      );
      await userEvent.click(screen.getByRole("button", { name: "dark" }));
      // The attribute applied AND the store snapshot follows — the toggle
      // can flip back even though nothing persisted.
      expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
      expect(screen.getByTestId("pref")).toHaveTextContent("dark");
      await userEvent.click(screen.getByRole("button", { name: "light" }));
      expect(document.documentElement.getAttribute("data-theme")).toBe("light");
      expect(screen.getByTestId("pref")).toHaveTextContent("light");
    } finally {
      setSpy.mockRestore();
      getSpy.mockRestore();
      // Reset the module-level fallback for later tests.
      window.localStorage.clear();
    }
  });
});
