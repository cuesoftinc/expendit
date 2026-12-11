import { beforeEach, expect, it } from "vitest";
import { getDb, resetDb } from "@/mocks/store";
import { POST } from "./route";

beforeEach(() => {
  resetDb();
});

it("returns quota_exceeded and Retry-After without creating a job or upload ticket", async () => {
  const db = getDb();
  const jobs = db.importJobs.length;
  const tickets = Object.keys(db.uploadTickets).length;
  const response = await POST(
    new Request("http://mock/api/mock/v1/import", {
      method: "POST",
      body: JSON.stringify({ file_name: "quota-exceeded.csv", size: 100 }),
    }),
  );
  expect(response.status).toBe(429);
  expect(response.headers.get("Retry-After")).toBe("3600");
  expect((await response.json()).error.code).toBe("quota_exceeded");
  expect(db.importJobs).toHaveLength(jobs);
  expect(Object.keys(db.uploadTickets)).toHaveLength(tickets);
});
