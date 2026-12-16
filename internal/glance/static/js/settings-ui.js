// Building blocks for the settings page

export function h(tag, props = {}, ...children) {
    const element = document.createElement(tag);

    for (const [key, value] of Object.entries(props || {})) {
        if (value === undefined || value === null || value === false) continue;
        if (key.startsWith("on")) element.addEventListener(key.slice(2), value);
        else if (key === "value" || key === "checked") element[key] = value;
        else element.setAttribute(key, value === true ? "" : value);
    }

    element.append(...children.flat(Infinity).filter(c => c !== null && c !== undefined && c !== false));
    return element;
}

export function clone(value) {
    return value === undefined ? undefined : JSON.parse(JSON.stringify(value));
}

// The IDs are how the server recognises things that already exist, so copies shouldn't have them
export function withoutIDs(value) {
    return JSON.parse(JSON.stringify(value), function (key, v) { return key === "$id" ? undefined : v; });
}

export async function api(method, path, body) {
    const isForm = body instanceof FormData;
    let response;

    try {
        response = await fetch(`${pageData.baseURL}/api/settings${path}`, {
            method,
            headers: body && !isForm ? { "Content-Type": "application/json" } : {},
            body: body && !isForm ? JSON.stringify(body) : body,
        });
    } catch {
        throw new Error("Could not reach Glance, is it still running?");
    }

    if (response.status === 401) {
        throw new Error("You've been logged out, log in again in another tab and then retry");
    }

    const result = await response.json().catch(() => ({ error: `Unexpected response (${response.status})` }));
    if (!response.ok) throw new Error(result.error || `Request failed (${response.status})`);
    return result;
}

const iconPaths = {
    drag: "M9 5h.01M9 12h.01M9 19h.01M15 5h.01M15 12h.01M15 19h.01",
    remove: "M6 18 18 6M6 6l12 12",
    copy: "M8 8V5a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1h-3M5 8h10a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1Z",
    home: "M3 11.5 12 4l9 7.5M5.5 9.5V20h13V9.5",
    edit: "M16.5 5 19 7.500 7.500 19 4 20l1-3.500L16.500 5Z",
    hidden: "M4 4l16 16M10 6.200A9.500 9.500 0 0 1 21 12a11 11 0 0 1-2.500 3.300M6.500 7.700A11 11 0 0 0 3 12a9.700 9.700 0 0 0 12.500 5",
    chevron: "m8 5 7 7-7 7",
};

export function icon(name) {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.classList.add("glyph", `glyph-${name}`);
    const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
    path.setAttribute("d", iconPaths[name]);
    svg.append(path);
    return svg;
}

export function iconButton(name, label, onclick, props = {}) {
    return h("button", { type: "button", class: "icon-button", title: label, "aria-label": label, onclick, ...props }, icon(name));
}

export function dragHandle(label) {
    return h("button", { type: "button", class: "icon-button drag", title: "Drag to move, or use the arrow keys", "aria-label": `Move ${label}` }, icon("drag"));
}

export function button(label, onclick, kind = "") {
    return h("button", { type: "button", class: `button ${kind}`, onclick }, label);
}

let nextID = 0;
export const uniqueID = () => `s${++nextID}`;

export function field(label, control, hint) {
    const input = control.matches("input, select, textarea") ? control : control.querySelector("input, select, textarea");
    if (input && !input.id) input.id = uniqueID();
    return h("div", { class: "field" },
        h("label", { for: input?.id }, label),
        control,
        hint && h("div", { class: "hint" }, hint),
    );
}

export function toggle(label, checked, onchange) {
    return h("label", { class: "toggle" },
        h("input", { type: "checkbox", checked: !!checked, onchange: e => onchange(e.target.checked) }),
        h("span", {}, label),
    );
}

export function select(options, value, onchange) {
    // Keep values that aren't known about rather than silently changing them
    if (!options.some(([v]) => v === value)) options = [...options, [value, value]];
    return h("select", { onchange: e => onchange(e.target.value) },
        options.map(([v, label]) => h("option", { value: v, selected: v === value }, label)));
}

export function dialog(title, { wide, onclose } = {}) {
    const body = h("div", { class: "dialog-body" });
    const error = h("div", { class: "dialog-error", role: "alert" });
    const actions = h("div", { class: "dialog-actions" });
    const titleID = uniqueID();
    const element = h("dialog", { class: wide ? "wide" : "", "aria-labelledby": titleID },
        h("div", { class: "dialog-header" }, h("h2", { id: titleID }, title), iconButton("remove", "Close", () => element.close())),
        body, error, actions,
    );

    element.addEventListener("close", e => {
        if (e.target !== element) return;
        element.remove();
        onclose?.();
    });

    document.body.append(element);
    element.showModal();

    return { element, body, actions, close: () => element.close(), error: message => error.textContent = message };
}

export function confirmDialog(title, message, action) {
    return new Promise(resolve => {
        let confirmed = false;
        const d = dialog(title, { onclose: () => resolve(confirmed) });
        d.body.append(h("p", {}, message));
        d.actions.append(button("Cancel", d.close), button(action, () => { confirmed = true; d.close(); }, "danger"));
    });
}

export function toast(message, isError) {
    document.querySelector(".toast")?.remove();
    const element = h("div", { class: `toast${isError ? " toast-error" : ""}`, role: isError ? "alert" : "status" }, message);
    // Has to be inside of an open dialog in order to be above it
    ([...document.querySelectorAll("dialog[open]")].pop() || document.body).append(element);
    setTimeout(() => element.remove(), isError ? 8000 : 3000);
}

/* Sorting */

// Children of the list that should be sortable need an `item` property. Items can be moved between lists that
// have the same group, after which `set` gets called for each of those lists with the items that are now in it.
export function sortable(list, group, set, done) {
    list.dataset.sort = group;
    list.sort = { set, done };
    return list;
}

const listsOf = group => [...document.querySelectorAll(`[data-sort="${group}"]`)];
const itemsOf = list => [...list.children].filter(c => "item" in c);

function commitSort(list) {
    const lists = listsOf(list.dataset.sort);
    for (const l of lists) l.sort.set(itemsOf(l).map(c => c.item));
    list.sort.done?.();
}

function sortTarget(handle) {
    let element = handle.parentElement;
    while (element && !("item" in element && element.parentElement?.sort)) element = element.parentElement;
    return element;
}

document.addEventListener("pointerdown", event => {
    const handle = event.target.closest?.(".drag");
    if (!handle || event.button !== 0) return;
    const element = sortTarget(handle);
    if (!element) return;

    event.preventDefault();
    const group = element.parentElement.dataset.sort;
    const origin = { list: element.parentElement, next: element.nextSibling };
    let x = event.clientX, y = event.clientY, frame;
    let moved = false;

    const place = () => {
        const under = document.elementFromPoint(x, y);
        const list = under?.closest(`[data-sort="${group}"]`);
        if (!list) return;

        const items = itemsOf(list).filter(i => i !== element);
        const over = items.find(i => i.contains(under));
        if (over) {
            const box = over.getBoundingClientRect();
            const before = y < box.top + box.height / 2;
            const reference = before ? over : over.nextSibling;
            if (reference !== element && !(before && over.previousSibling === element)) list.insertBefore(element, reference);
        } else if (element.parentElement !== list) {
            list.append(element);
        }
    };

    const scroll = () => {
        const edge = 70;
        const speed = y < edge ? y - edge : y > innerHeight - edge ? y - innerHeight + edge : 0;
        if (speed && moved) {
            scrollBy({ top: speed / 4, behavior: "instant" });
            place();
        }
        frame = requestAnimationFrame(scroll);
    };

    const move = e => {
        if (!moved && Math.hypot(e.clientX - x, e.clientY - y) < 4) return;
        if (!moved) {
            moved = true;
            element.classList.add("dragging");
            document.documentElement.classList.add("is-dragging");
        }
        x = e.clientX;
        y = e.clientY;
        place();
    };

    const stop = cancelled => {
        cancelAnimationFrame(frame);
        removeEventListener("pointermove", move);
        removeEventListener("pointerup", up);
        removeEventListener("pointercancel", cancel);
        element.classList.remove("dragging");
        document.documentElement.classList.remove("is-dragging");
        if (cancelled) origin.list.insertBefore(element, origin.next);
        else if (moved) commitSort(element.parentElement);
    };
    const up = () => stop(false);
    const cancel = () => stop(true);

    addEventListener("pointermove", move);
    addEventListener("pointerup", up);
    addEventListener("pointercancel", cancel);
    frame = requestAnimationFrame(scroll);
});

document.addEventListener("keydown", event => {
    if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
    const handle = event.target.closest?.(".drag");
    const element = handle && sortTarget(handle);
    if (!element) return;

    event.preventDefault();
    const list = element.parentElement;
    const items = itemsOf(list);
    const index = items.indexOf(element);
    const lists = listsOf(list.dataset.sort);
    const up = event.key === "ArrowUp";

    if (up ? index > 0 : index < items.length - 1) {
        up ? items[index - 1].before(element) : items[index + 1].after(element);
    } else {
        const other = lists[lists.indexOf(list) + (up ? -1 : 1)];
        if (!other) return;
        up ? other.append(element) : other.prepend(element);
    }

    commitSort(element.parentElement);
    handle.focus();
});

/* Icons */

export function iconURL(value) {
    if (!value) return "";
    value = value.replace(/^auto-invert /, "");
    const [, prefix, name] = value.match(/^([a-z]+):(.*)$/) || [];
    if (prefix === "upload") return `${pageData.baseURL}/user-icons/${encodeURIComponent(name)}`;

    let [, base, ext] = (name || "").match(/^([^.]*)(?:\.(.*))?$/) || [];
    if (!["svg", "png", "webp"].includes(ext)) ext = "svg";

    switch (prefix) {
        case "si": return `https://cdn.jsdelivr.net/npm/simple-icons@latest/icons/${base}.svg`;
        case "di": return `https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/${ext}/${base}.${ext}`;
        case "mdi": return `https://cdn.jsdelivr.net/npm/@mdi/svg@latest/svg/${base}.svg`;
        case "sh": return `https://cdn.jsdelivr.net/gh/selfhst/icons@main/${ext}/${base}.${ext}`;
    }

    return value.startsWith("/") ? pageData.baseURL + value : value;
}

export function iconImage(value) {
    if (!value) return h("span", { class: "icon-image" });
    const flat = /^(auto-invert |si:|mdi:)/.test(value);
    return h("img", {
        class: `icon-image${flat ? " flat-icon" : ""}`, src: iconURL(value), alt: "",
        onerror: e => { e.target.classList.add("icon-missing"); e.target.title = "This icon could not be loaded"; },
    });
}

let selfhstIcons;
export function loadSelfhstIcons() {
    selfhstIcons ??= fetch("https://cdn.jsdelivr.net/gh/selfhst/icons@main/index.json")
        .then(r => { if (!r.ok) throw new Error(); return r.json(); })
        .then(list => list.map(i => ({
            name: i.Name, reference: i.Reference, tags: i.Tags || "", light: i.Light === "Yes", dark: i.Dark === "Yes",
            extension: i.SVG === "Yes" ? "" : i.PNG === "Yes" ? ".png" : ".webp",
        })))
        .catch(() => { selfhstIcons = null; throw new Error("Could not load the list of icons from selfh.st"); });
    return selfhstIcons;
}

const simplify = s => s.toLowerCase().replace(/[^a-z0-9]/g, "");

// Finds an icon for a container based on its image and name
export async function suggestIcon(container) {
    const icons = new Map((await loadSelfhstIcons()).map(i => [simplify(i.reference), i]));
    const image = container.image.split("@")[0].split("/").pop().split(":")[0];
    const project = container.project || "";

    for (const name of [image, container.name, project, image.split(/[-_]/)[0], container.name.split(/[-_]/)[0]]) {
        const simple = simplify(name);
        if (simple.length < 4) continue;
        const match = icons.get(simple) || icons.get(simple.replace(/\d+$/, "")) || icons.get(simple + "ql");
        if (match) return `sh:${match.reference}${match.extension}`;
    }
}

export async function uploadImage(file) {
    const form = new FormData();
    form.append("icon", file);
    return (await api("POST", "/icons", form)).name;
}

export function filePicker(onfile) {
    const input = h("input", { type: "file", accept: "image/png,image/jpeg,image/webp,image/gif,image/svg+xml,.ico,.svg", onchange: () => input.files[0] && onfile(input.files[0]) });
    input.click();
}

// `uploads` is the list of names of already uploaded icons and will be kept up to date
export function pickIcon({ current, search, uploads, onpick }) {
    const d = dialog("Choose an icon", { wide: true });
    const pick = value => { onpick(value); d.close(); };

    const results = h("div", { class: "icon-grid", "aria-live": "polite" });
    const query = h("input", { type: "text", placeholder: "Search selfh.st icons", value: search || "", oninput: () => showResults() });
    const variant = select([["", "Color"], ["light", "Light"], ["dark", "Dark"]], "", () => showResults());
    variant.setAttribute("aria-label", "Variant");

    const tile = (value, label) => h("button", { type: "button", class: "icon-tile", title: label, onclick: () => pick(value) }, iconImage(value), h("span", {}, label));

    const showResults = async () => {
        let icons;
        try {
            icons = await loadSelfhstIcons();
        } catch (e) {
            results.replaceChildren(h("p", { class: "hint" }, e.message));
            return;
        }

        const wanted = simplify(query.value);
        const suffix = variant.value ? `-${variant.value}` : "";
        const rank = i => {
            const name = simplify(i.name), reference = simplify(i.reference);
            return name === wanted || reference === wanted ? 0 : name.startsWith(wanted) ? 1 : name.includes(wanted) || reference.includes(wanted) ? 2 : simplify(i.tags).includes(wanted) ? 3 : 4;
        };

        const matches = icons
            .filter(i => !variant.value || i[variant.value])
            .map(i => [rank(i), i]).filter(([r]) => r < 4)
            .sort((a, b) => a[0] - b[0]).slice(0, 80)
            .map(([, i]) => tile(`sh:${i.reference}${suffix}${i.extension}`, i.name));

        results.replaceChildren(...matches.length ? matches : [h("p", { class: "hint" }, "Nothing found. Try another name or upload your own.")]);
    };

    const uploaded = h("div", { class: "icon-grid" });
    const showUploads = () => uploaded.replaceChildren(
        ...uploads.map(name => h("div", { class: "icon-tile-wrapper" },
            tile(`upload:${name}`, name.replace(/-[0-9a-f]{8}\.\w+$/, "")),
            iconButton("remove", `Delete ${name}`, async () => {
                if (!await confirmDialog("Delete icon?", "Anything that uses it will be left without an icon.", "Delete icon")) return;
                try {
                    await api("DELETE", `/icons/${encodeURIComponent(name)}`);
                    uploads.splice(uploads.indexOf(name), 1);
                    showUploads();
                } catch (e) { d.error(e.message); }
            }),
        )),
        ...uploads.length ? [] : [h("p", { class: "hint" }, "Icons that you upload will be kept here for reuse.")],
    );

    const upload = async file => {
        d.error("");
        try {
            const name = await uploadImage(file);
            if (!uploads.includes(name)) uploads.push(name);
            pick(`upload:${name}`);
        } catch (e) { d.error(e.message); }
    };

    const manual = h("input", { type: "text", value: current || "", placeholder: "di:immich, mdi:server, si:docker or a URL" });

    d.body.append(
        h("div", { class: "icon-search" }, query, variant),
        results,
        h("h3", {}, "Your icons"),
        uploaded,
        h("div", {}, button("Upload an image", () => filePicker(upload))),
        field("Or enter one", h("div", { class: "input-row" }, manual, button("Use", () => pick(manual.value.trim()))),
            "di: is Dashboard Icons, mdi: is Material Design Icons and si: is Simple Icons"),
    );
    d.element.addEventListener("dragover", e => e.preventDefault());
    d.element.addEventListener("drop", e => { e.preventDefault(); if (e.dataTransfer.files[0]) upload(e.dataTransfer.files[0]); });

    showUploads();
    showResults();
    query.focus();
    query.select();
}

/* Colors, which the config has as "hue saturation lightness" */

export function hslToHex(value) {
    const [hue, s, l] = value.match(/[\d.]+/g).map(Number);
    const a = s / 100 * Math.min(l / 100, 1 - l / 100);
    const channel = n => {
        const k = (n + hue / 30) % 12;
        return Math.round(255 * (l / 100 - a * Math.max(-1, Math.min(k - 3, 9 - k, 1)))).toString(16).padStart(2, "0");
    };
    return `#${channel(0)}${channel(8)}${channel(4)}`;
}

export function hexToHSL(hex) {
    const [r, g, b] = hex.match(/\w\w/g).map(c => parseInt(c, 16) / 255);
    const max = Math.max(r, g, b), min = Math.min(r, g, b), d = max - min, l = (max + min) / 2;
    const s = d && d / (1 - Math.abs(2 * l - 1));
    const hue = !d ? 0 : max === r ? ((g - b) / d + 6) % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4;
    return [hue * 60, s * 100, l * 100].map(n => Math.round(n * 10) / 10).join(" ");
}

export function colorInput(value, fallback, onchange) {
    const input = h("input", { type: "color", value: hslToHex(value || fallback), oninput: e => { reset.hidden = false; onchange(hexToHSL(e.target.value)); } });
    const reset = button("Reset", () => { input.value = hslToHex(fallback); reset.hidden = true; onchange(undefined); }, "quiet");
    reset.hidden = !value;
    return h("div", { class: "input-row" }, input, reset);
}
