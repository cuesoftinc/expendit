import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { ApiError } from "@/models/repositories";
import { ImportsView } from "./ImportsView";

const upload = vi.fn();
let activeOrgId: string | undefined = "org-1";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn() }),
  useSearchParams: () => new URLSearchParams(),
}));

vi.mock("@/controllers", () => ({
  useOrg: () => ({ activeOrgId }),
  useImportsController: () => ({
    jobs: [],
    activeJob: null,
    loading: false,
    error: null,
    upload,
  }),
}));

describe("ImportsView empty state", () => {
  afterEach(() => vi.restoreAllMocks());

  beforeEach(() => {
    upload.mockReset();
    activeOrgId = "org-1";
  });

  it("opens the file picker when 'Upload statement' is clicked", () => {
    render(<ImportsView />);
    const input = screen.getByLabelText("Upload files") as HTMLInputElement;
    const click = vi.spyOn(input, "click");

    fireEvent.click(screen.getByRole("button", { name: "Upload statement" }));

    expect(click).toHaveBeenCalledTimes(1);
  });

  it("tells the user why nothing was uploaded when no organization is selected", () => {
    activeOrgId = undefined;
    render(<ImportsView />);
    const input = screen.getByLabelText("Upload files") as HTMLInputElement;
    const file = new File(["a,b"], "june.csv", { type: "text/csv" });

    fireEvent.change(input, { target: { files: [file] } });

    expect(upload).not.toHaveBeenCalled();
    expect(
      screen.getByText("Select an organization before uploading a statement."),
    ).toBeTruthy();
  });
  it.each(["3600", "Mon, 30 Nov 2026 13:00:00 GMT"])(
    "shows the daily upload allowance and Retry-After time (%s) in the dropzone",
    async (retryAfter) => {
      const now = Date.parse("2026-11-30T12:00:00Z");
      vi.spyOn(Date, "now").mockReturnValue(now);
      upload.mockRejectedValue(
        new ApiError(
          429,
          "quota_exceeded",
          "Today's upload allowance is used up",
          {},
          retryAfter,
        ),
      );
      render(<ImportsView />);
      fireEvent.change(screen.getByLabelText("Upload files"), {
        target: {
          files: [new File(["a,b"], "june.csv", { type: "text/csv" })],
        },
      });
      expect(await screen.findByRole("alert")).toHaveTextContent(
        `Today’s upload allowance is used up. Try again after ${new Date("2026-11-30T13:00:00Z").toLocaleString()}.`,
      );
    },
  );

  it.each([null, "invalid"])(
    "explains the quota without inventing a retry time when Retry-After is %s",
    async (retryAfter) => {
      upload.mockRejectedValue(
        new ApiError(429, "quota_exceeded", "Quota", {}, retryAfter),
      );
      render(<ImportsView />);
      fireEvent.change(screen.getByLabelText("Upload files"), {
        target: {
          files: [new File(["a,b"], "june.csv", { type: "text/csv" })],
        },
      });
      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Today’s upload allowance is used up. Please try again later.",
      );
    },
  );
});
