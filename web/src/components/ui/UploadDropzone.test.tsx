import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import UploadDropzone from "./UploadDropzone";

describe("UploadDropzone (design.md §8.2, MI-2)", () => {
  it("browse input forwards files", async () => {
    const onFiles = vi.fn();
    render(<UploadDropzone onFiles={onFiles} />);
    const file = new File(["a,b"], "statement.csv", { type: "text/csv" });
    await userEvent.upload(screen.getByLabelText("Upload files"), file);
    expect(onFiles).toHaveBeenCalledWith([file]);
  });
});
