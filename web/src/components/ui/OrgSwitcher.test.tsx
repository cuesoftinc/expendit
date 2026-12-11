import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { Org } from "@/models";
import OrgSwitcher from "./OrgSwitcher";

const orgs: Org[] = [
  {
    id: "org-p",
    name: "Ada (personal)",
    kind: "personal",
    currency: "NGN",
    country: "NG",
    fiscal_year_end: "12-31",
    created_at: "2026-01-01T00:00:00Z",
  },
  {
    id: "org-c",
    name: "Bellafricana Ltd",
    kind: "company",
    currency: "NGN",
    country: "NG",
    fiscal_year_end: "12-31",
    created_at: "2026-01-01T00:00:00Z",
  },
];

describe("OrgSwitcher (design.md §8.2b)", () => {
  it("open lists all orgs, marks current, and selects", async () => {
    const onSelect = vi.fn();
    render(
      <OrgSwitcher orgs={orgs} currentOrgId="org-c" onSelect={onSelect} />,
    );
    await userEvent.click(screen.getByRole("button"));
    const options = screen.getAllByRole("option");
    expect(options).toHaveLength(2);
    expect(
      screen.getByRole("option", { name: /Bellafricana/ }),
    ).toHaveAttribute("aria-selected", "true");
    await userEvent.click(screen.getByRole("option", { name: /Ada/ }));
    expect(onSelect).toHaveBeenCalledWith("org-p");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });
});
