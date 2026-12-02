import { afterEach, expect, it, vi } from "vitest";
import { resetDb } from "@/mocks/store";
import { PATCH } from "../mapping/route";
import { POST } from "./route";

afterEach(() => vi.restoreAllMocks());

it("rejects confirmation until the latest mapping edit has been validated", async () => {
  const now = 10000;
  vi.spyOn(Date, "now").mockReturnValue(now);
  const db = resetDb();
  const statement = db.statements.find(
    (item) => item.mapping_status === "confirmed",
  )!;
  statement.mapping_status = "staged";
  const params = { params: Promise.resolve({ id: statement.id }) };
  const headers = { "X-Org-Id": statement.org_id };
  const edited = await PATCH(
    new Request("http://mock", {
      method: "PATCH",
      headers,
      body: JSON.stringify({ updates: [] }),
    }),
    params,
  );
  expect(edited.status).toBe(200);
  const pending = await POST(
    new Request("http://mock", { method: "POST", headers }),
    params,
  );
  expect(pending.status).toBe(409);
  expect((await pending.json()).error.code).toBe("validation_pending");
  expect(statement.mapping_status).toBe("staged");
  vi.mocked(Date.now).mockReturnValue(now + 2000);
  const done = await POST(
    new Request("http://mock", { method: "POST", headers }),
    params,
  );
  expect(done.status).toBe(200);
  expect((await done.json()).mapping_status).toBe("confirmed");
});
