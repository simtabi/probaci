import { assertEquals } from "@std/assert";
import { add } from "./sum.ts";

Deno.test("adds", () => {
  assertEquals(add(1, 2), 3);
});
