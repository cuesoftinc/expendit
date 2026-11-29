// @vitest-environment node

import { afterEach, describe, expect, it, vi } from "vitest";
import { importsRepo } from "./imports";

const jsonResponse = (body: unknown) =>
  new Response(JSON.stringify(body), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });

describe("importsRepo.confirm", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("sends no body for an ordinary confirmation", async () => {
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async () =>
        jsonResponse({ imported: 1, discarded: 0 }),
      );
    await importsRepo.confirm("job-1", { orgId: "org-1" });
    const [url, init] = fetchSpy.mock.calls[0];
    expect(String(url)).toBe("/api/mock/v1/import/job-1/confirm");
    expect(init?.body).toBeUndefined();
  });

  it("sends the acceptance only when the person accepted the missing rows", async () => {
    const fetchSpy = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation(async () =>
        jsonResponse({ imported: 1, discarded: 0 }),
      );
    await importsRepo.confirm("job-1", { acceptIncomplete: true });
    expect(JSON.parse(String(fetchSpy.mock.calls[0][1]?.body))).toEqual({
      accept_incomplete: true,
    });
    await importsRepo.confirm("job-1", { acceptIncomplete: false });
    expect(fetchSpy.mock.calls[1][1]?.body).toBeUndefined();
  });
});
