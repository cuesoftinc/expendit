import { expect, test } from "@playwright/test";

/**
 * Marketing nav/footer parity canon (2026-07-19): canonical link
 * inventory on the A1 nav + A11 footer.
 */

const GITHUB = "https://github.com/cuesoftinc/expendit";
const DOCS = "https://cuesoft.gitbook.io/expendit";

const STAR_NAME = "Star cuesoftinc/expendit on GitHub";

// The GitHub item renders as the star badge (canon revision 2026-07-19);
// its accessible name is the badge aria-label.
const NAV_LINKS: Array<[string, string]> = [
  ["Features", "#product"],
  ["Pricing", "#compare"],
  ["Docs", DOCS],
  [STAR_NAME, GITHUB],
];

const FOOTER_LINKS: Array<[string, string, string]> = [
  // [column, label, href]
  ["Product", "Features", "#product"],
  ["Product", "Pricing", "#compare"],
  ["Product", "Try Cloud", "/signin"],
  ["Product", "Self Host", "#self-host"],
  ["Docs", "Docs", DOCS],
  ["Docs", "Quickstart", `${DOCS}/setup`],
  // In-product Scalar reference (X-2) — /docs/api renders the spec.
  ["Docs", "API reference", "/docs/api"],
  ["Docs", "Self-host guide", `${DOCS}/system/deployment`],
  ["Community", "GitHub", GITHUB],
  ["Community", "Discord", "https://discord.gg/CDfZxxrxbb"],
  ["Community", "Roadmap", `${DOCS}/product/roadmap`],
  ["Community", "CueLABS™", "https://cuelabs.cuesoft.io"],
  ["Legal", "Privacy", "https://privacy.cuesoft.io"],
  ["Legal", "Terms", "https://terms.cuesoft.io"],
  ["Legal", "Status", "https://status.cuesoft.io"],
];

test("nav carries the canonical 4 links + Sign in + Try Cloud CTA", async ({
  page,
}) => {
  await page.goto("/");
  const nav = page.getByRole("navigation", { name: "Marketing" }).first();
  for (const [label, href] of NAV_LINKS) {
    await expect(nav.getByRole("link", { name: label })).toHaveAttribute(
      "href",
      href,
    );
  }
  // TEST_MODE: the star badge stays neutral — no hardcoded count.
  await expect(nav.getByRole("link", { name: STAR_NAME })).toHaveText("Star");
  await expect(nav.getByRole("link", { name: "Sign in" })).toHaveAttribute(
    "href",
    "/signin",
  );
  await expect(nav.getByRole("link", { name: "Try Cloud" })).toHaveAttribute(
    "href",
    "/signin",
  );

  // Cursor affordance canon [Specified 2026-07-19]: pointer on enabled
  // controls and links.
  const cursorOf = (locator: ReturnType<typeof nav.getByRole>) =>
    locator.evaluate((el) => getComputedStyle(el).cursor);
  expect(
    await cursorOf(nav.getByRole("button", { name: /^Theme: .* — switch to/ })),
  ).toBe("pointer");
  expect(await cursorOf(nav.getByRole("link", { name: "Docs" }))).toBe(
    "pointer",
  );
});

test("footer carries the 4-column canonical inventory + legal bar", async ({
  page,
}) => {
  await page.goto("/");
  const footer = page.locator("footer");
  for (const [column, label, href] of FOOTER_LINKS) {
    const nav = footer.getByRole("navigation", { name: column });
    await expect(nav.getByRole("link", { name: label })).toHaveAttribute(
      "href",
      href,
    );
  }
  // Legal bar: verbatim line with linked Cuesoft Inc. + MIT License,
  // Security Policy CTA to SECURITY.md, and a real language control.
  await expect(
    footer.getByText(/© Cuesoft Inc\. 2026\. Expendit\. CueLABS™ Division\./),
  ).toBeVisible();
  await expect(
    footer.getByRole("link", { name: "Cuesoft Inc." }),
  ).toHaveAttribute("href", "https://cuesoft.io");
  await expect(
    footer.getByRole("link", { name: "CueLABS™ Division" }),
  ).toHaveAttribute("href", "https://cuelabs.cuesoft.io");
  await expect(
    footer.getByRole("link", { name: "MIT License" }),
  ).toHaveAttribute("href", `${GITHUB}/blob/main/LICENSE`);
  await expect(
    footer.getByRole("link", { name: "View Security Policy" }),
  ).toHaveAttribute("href", `${GITHUB}/blob/main/SECURITY.md`);
  await expect(footer.getByRole("combobox", { name: "Language" })).toHaveValue(
    "en",
  );
});
