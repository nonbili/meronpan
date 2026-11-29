import { afterEach, describe, expect, it } from "bun:test";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { App } from "../App";
import {
  cleanupAppTests,
  defaultMockResponses,
  installMockBridge,
} from "../test-helpers";

afterEach(cleanupAppTests);

describe("PairingDialog", () => {
  it("shows pairing approval dialog with 6-digit code and resolves on Allow", async () => {
    const resolved: { id: string; approve: boolean }[] = [];
    installMockBridge(
      defaultMockResponses({
        "pairing.pending": () => [
          {
            id: "pair-1",
            clientName: "Meron",
            code: "123456",
            createdAt: "2026-11-30T00:00:00Z",
          },
        ],
        "pairing.resolve": (payload) => {
          resolved.push({ id: payload.id, approve: payload.approve });
          return [];
        },
      }),
    );

    const { getByText, queryByText } = render(<App />);
    await waitFor(() => {
      expect(getByText("Allow Meron?")).toBeTruthy();
      expect(getByText("123 456")).toBeTruthy();
    });
    fireEvent.click(getByText("Allow"));
    await waitFor(() => {
      expect(resolved).toEqual([{ id: "pair-1", approve: true }]);
      expect(queryByText("Allow Meron?")).toBeNull();
    });
  });
});
