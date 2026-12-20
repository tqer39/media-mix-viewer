import { afterAll } from "vitest";

// Preact runs effects from a 35 ms timer that calls cancelAnimationFrame. Let a
// timer scheduled by the last test fire before the DOM environment is torn
// down; otherwise it throws in whichever test file runs next.
afterAll(() => new Promise((resolve) => setTimeout(resolve, 50)));
