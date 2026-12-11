import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { LayoutDashboard, ArrowLeftRight } from "lucide-react";
import AppNav, { NavGroupLabel, NavItem } from "./AppNav";

const prefetch = vi.fn();
vi.mock("next/navigation", () => ({
  useRouter: () => ({ prefetch }),
}));

const nav = (collapsed: boolean, onCollapsedChange = vi.fn()) => (
  <AppNav
    collapsed={collapsed}
    onCollapsedChange={onCollapsedChange}
    orgSwitcher={<div data-testid="org-slot" />}
  >
    <NavGroupLabel>Workspace</NavGroupLabel>
    <NavItem icon={LayoutDashboard} label="Overview" active />
    <NavItem
      icon={ArrowLeftRight}
      label="Transactions"
      badgeCount={3}
      href="/dashboard/transactions"
    />
  </AppNav>
);

describe("AppNav / NavItem (design.md §8.2b)", () => {
  it("collapse toggle flips the state", async () => {
    const onCollapsedChange = vi.fn();
    render(nav(false, onCollapsedChange));
    await userEvent.click(
      screen.getByRole("button", { name: "Collapse navigation" }),
    );
    expect(onCollapsedChange).toHaveBeenCalledWith(true);
  });

  it("intent prefetch: first pointerenter fires router.prefetch, once", async () => {
    prefetch.mockClear();
    render(nav(false));
    const link = screen.getByRole("link", { name: /Transactions/ });
    await userEvent.hover(link);
    await userEvent.unhover(link);
    await userEvent.hover(link);
    expect(prefetch).toHaveBeenCalledTimes(1);
    expect(prefetch).toHaveBeenCalledWith("/dashboard/transactions");
  });
});
