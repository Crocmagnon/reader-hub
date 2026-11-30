// Completes the last value of a comma-separated field from its datalist: each
// option of a checked source is offered after the values already typed, minus
// those values. Without this script the datalist completes the first value,
// from every source.
"use strict";
const values = new Map(); // datalist id → its original options: [{value, sources}]

function offer(input) {
  const list = input.list;
  if (!values.has(list.id)) {
    values.set(list.id, [...list.options].map((o) => ({ value: o.value, sources: o.dataset.sources.split(", ") })));
  }
  const checked = new Set([...input.form.querySelectorAll('input[name="sources"]:checked')].map((c) => c.value));
  const cut = input.value.lastIndexOf(",");
  const head = cut < 0 ? "" : input.value.slice(0, cut + 1).replace(/\s*$/, " ");
  const typed = new Set(head.split(",").map((v) => v.trim()));
  list.replaceChildren(...values.get(list.id)
    .filter((o) => o.sources.some((s) => checked.has(s)) && !typed.has(o.value))
    .map((o) => new Option("", head + o.value)));
}

for (const type of ["focusin", "input"]) {
  document.addEventListener(type, (e) => {
    const input = e.target;
    if (input instanceof HTMLInputElement && input.hasAttribute("data-complete") && input.list && input.form) offer(input);
  });
}
