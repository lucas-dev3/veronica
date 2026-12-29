import { expect, test } from "vitest";
import { worthTelling } from "./update";

test("a version put off is not announced again, a later one is", () => {
  const found = { version: "1.1.0", notes: "" };
  expect(worthTelling(found, null)).toEqual(found);
  expect(worthTelling(found, "1.1.0")).toBeNull();
  expect(worthTelling(found, "1.0.0")).toEqual(found);
  expect(worthTelling(null, null)).toBeNull();
});
