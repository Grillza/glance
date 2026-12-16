import {
    h, api, clone, withoutIDs, icon, iconButton, dragHandle, button, field, toggle, select, dialog, confirmDialog, toast,
    sortable, uniqueID, iconImage, pickIcon, suggestIcon, uploadImage, filePicker, colorInput, hslToHex,
} from "./settings-ui.js";
import { commonFields, widgetTypes, themePresets } from "./settings-schema.js";

const content = document.getElementById("settings-content");
const nav = document.getElementById("settings-nav");
const saveBar = document.getElementById("settings-save-bar");

// `config` and `containers` are what's being edited, they get saved together
const state = {
    server: null,
    config: {},
    homePage: null, // the page object rather than its slug since that can change
    containers: {},
    live: [], // containers as they are in Docker
    liveError: "",
    saved: {},
    saving: false,
    selectedPage: null,
    expandedContainers: new Set(),
};

/* Loading and saving */

function slugOf(page) {
    return page.slug || String(page.name ?? "").toLowerCase().replace(/[\s\\/?#%]+/g, "-").replace(/^-+|-+$/g, "");
}

const pages = () => state.config.pages || [];
const isEditablePage = page => page && typeof page === "object" && Array.isArray(page.columns);

// The parts of the settings that get saved, each as JSON so that they can be compared
function serialize() {
    const home = state.homePage;
    const parts = {
        "theme": state.config.theme,
        "branding": state.config.branding,
        "pages": state.config.pages,
        "home-page": !home || home === pages()[0] ? null : slugOf(home),
    };

    for (const key of ["theme", "branding"]) {
        if (parts[key] && Object.keys(parts[key]).length === 0) parts[key] = null;
    }

    const serialized = Object.fromEntries(Object.entries(parts).map(([k, v]) => [k, JSON.stringify(v ?? null)]));
    serialized.containers = JSON.stringify(state.containers);
    return serialized;
}

function changedParts() {
    const current = serialize();
    return Object.keys(current).filter(key => current[key] !== state.saved[key]);
}

function setServerState(server) {
    const selected = state.selectedPage && slugOf(state.selectedPage);
    state.server = server;
    state.config = clone(server.config);
    state.containers = clone(server.containers);
    state.homePage = pages().find(p => isEditablePage(p) && slugOf(p) === state.config["home-page"]) || pages()[0] || null;
    state.selectedPage = pages().find(p => isEditablePage(p) && slugOf(p) === selected) || null;
    state.saved = serialize();
}

async function loadContainers() {
    try {
        state.live = (await api("GET", "/containers")).containers;
        state.liveError = "";
    } catch (e) {
        state.liveError = e.message;
    }
}

async function save() {
    const changes = changedParts();
    if (!changes.length || state.saving) return;

    const request = { revision: state.server.revision, config: {} };
    const current = serialize();
    for (const key of changes) {
        if (key === "containers") request.containers = state.containers;
        else request.config[key] = JSON.parse(current[key]);
    }

    state.saving = true;
    changed();

    try {
        setServerState(await api("PUT", "", request));
        // Show the new theme instead of one that was previously chosen through the theme picker
        if (changes.includes("theme")) await fetch(`${pageData.baseURL}/api/set-theme/default`, { method: "POST" }).catch(() => {});
        toast("Saved");
        render();
    } catch (e) {
        toast(e.message, true);
    } finally {
        state.saving = false;
        changed();
    }
}

function discard() {
    setServerState(state.server);
    previewTheme();
    render();
    changed();
}

// To be called after every change
function changed() {
    const dirty = changedParts().length > 0;
    saveBar.classList.toggle("visible", dirty);
    if (!dirty) return saveBar.replaceChildren();

    const saveButton = button(state.saving ? "Saving…" : "Save", save, "primary");
    const discardButton = button("Discard", discard);
    saveButton.disabled = discardButton.disabled = state.saving;
    saveBar.replaceChildren(h("span", {}, "Unsaved changes"), discardButton, saveButton);
}

addEventListener("beforeunload", e => { if (changedParts().length) e.preventDefault(); });
addEventListener("keydown", e => {
    if ((e.ctrlKey || e.metaKey) && e.key === "s" && !document.querySelector("dialog[open]")) {
        e.preventDefault();
        document.activeElement?.blur?.();
        save();
    }
});

function setOrDelete(object, key, value) {
    if (value === undefined || value === "" || value === false || value === null) delete object[key];
    else object[key] = value;
}

/* Containers */

const overrideOf = c => state.containers.containers[c.name] || {};

function customize(c, key, value) {
    const all = state.containers.containers;
    const override = all[c.name] ??= {};
    if (value === undefined || value === "" && !["description", "group", "parent"].includes(key)) delete override[key];
    else override[key] = value;
    if (!Object.keys(override).length) delete all[c.name];
}

// Same but without keeping a customisation that has no effect
const customizeFrom = (c, key, value) => customize(c, key, value === c.defaults[key] ? undefined : value);
const valueOf = (c, key) => overrideOf(c)[key] ?? c.defaults[key];
const displayName = c => valueOf(c, "name") || c.name;
const containerNamed = name => state.live.find(c => c.name === name);

function stackParentOf(c) {
    const directParent = x => { const name = valueOf(x, "parent"); return name && name !== x.name ? containerNamed(name) : undefined; };
    const seen = new Set();
    let top = c;
    while (directParent(top)) {
        if (seen.has(top)) return undefined;
        seen.add(top);
        top = directParent(top);
    }
    return top === c ? undefined : top;
}

const stackedUnder = c => state.live.filter(x => stackParentOf(x) === c);
const topLevel = () => state.live.filter(c => !stackParentOf(c));

function groupNames() {
    const names = [...state.containers.groups];
    for (const name of state.live.map(c => valueOf(c, "group")).filter(Boolean).sort()) {
        if (!names.includes(name)) names.push(name);
    }
    return names;
}

function linkOf(c) {
    const o = overrideOf(c);
    const address = state.containers["server-address"] || location.hostname;
    if (o.link === "none") return "";
    if (o.link === "custom") return (o.url || "").replaceAll("{host}", address);
    if (!o.link && c.defaults.url) return c.defaults.url;

    const port = o.port || c["default-port"];
    if (!port) return "";
    const scheme = o.scheme || (c.ports.find(p => p.public === port)?.https ? "https" : "http");
    const host = address.split(":").length > 2 && !address.startsWith("[") ? `[${address}]` : address;
    return `${scheme}://${host}:${port}${o.path ? "/" + o.path.replace(/^\//, "") : ""}`;
}

function inOrder(containers) {
    const order = state.containers.sort === "manual" ? state.containers.order : [];
    const position = c => { const i = order.indexOf(c.name); return i === -1 ? Infinity : i; };
    return [...containers].sort((a, b) => {
        const pa = position(a), pb = position(b);
        return pa !== pb ? (pa < pb ? -1 : 1) : displayName(a).localeCompare(displayName(b));
    });
}

function renameGroup(from, to) {
    for (const c of state.live) if (valueOf(c, "group") === from) customizeFrom(c, "group", to);

    // Containers that currently don't exist may still come back
    for (const o of Object.values(state.containers.containers)) if (o.group === from) o.group = to;

    state.containers.groups = [...new Set(groupNames().map(g => g === from ? to : g).filter(Boolean))];

    const visit = widgets => widgets?.forEach(w => {
        if (w?.type === "docker-containers" && w.category === from) setOrDelete(w, "category", to);
        visit(w?.widgets);
    });
    pages().filter(isEditablePage).forEach(p => p.columns.forEach(c => visit(c.widgets)));
}

function promptForGroup(oncreate) {
    const d = dialog("New group");
    const input = h("input", { type: "text", placeholder: "Media", onkeydown: e => e.key === "Enter" && create() });
    const create = () => {
        const name = input.value.trim();
        if (!name) return d.error("Give the group a name");
        if (groupNames().includes(name)) return d.error("There's already a group with this name");
        state.containers.groups = [...groupNames(), name];
        d.close();
        oncreate(name);
    };
    d.body.append(field("Name", input));
    d.actions.append(button("Cancel", d.close), button("Create group", create, "primary"));
    input.focus();
}

function containerPanel(c, refresh) {
    const o = overrideOf(c);
    const set = (key, value) => { customize(c, key, value); refresh(); changed(); };
    const rerender = () => { render(); changed(); };
    const parent = stackParentOf(c);
    const children = stackedUnder(c);

    const text = (key, placeholder) => h("input", { type: "text", value: overrideOf(c)[key] ?? "", placeholder: placeholder || "", oninput: e => set(key, e.target.value || undefined) });

    const description = h("input", {
        type: "text", value: valueOf(c, "description"), placeholder: "None",
        oninput: e => { customizeFrom(c, "description", e.target.value); refresh(); changed(); },
    });

    const iconPreview = h("span", { class: "icon-preview" });
    const showIcon = () => iconPreview.replaceChildren(iconImage(valueOf(c, "icon") || "si:docker"));
    const resetIcon = button("Reset", () => { set("icon", undefined); showIcon(); resetIcon.hidden = true; }, "quiet");
    resetIcon.hidden = !o.icon;
    showIcon();

    const iconControl = h("div", { class: "input-row" },
        iconPreview,
        button("Choose icon", () => pickIcon({
            current: valueOf(c, "icon"), search: displayName(c), uploads: state.server.icons,
            onpick: value => { set("icon", value || undefined); showIcon(); resetIcon.hidden = !value; },
        })),
        resetIcon,
    );

    const groupControl = parent
        ? h("div", { class: "hint" }, `Same as ${displayName(parent)}`)
        : select([["", "No group"], ...groupNames().map(g => [g, g]), ["\n", "New group…"]], valueOf(c, "group"), value => {
            if (value !== "\n") { customizeFrom(c, "group", value); return rerender(); }
            render();
            promptForGroup(name => { customizeFrom(c, "group", name); rerender(); });
        });

    const stackControl = select(
        [["", "Not stacked"], ...inOrder(topLevel().filter(x => x !== c && !children.includes(x))).map(x => [x.name, displayName(x)])],
        parent?.name || "",
        value => {
            customizeFrom(c, "parent", value);
            if (value) state.expandedContainers.delete(c.name);
            rerender();
        },
    );

    const linkDetails = h("div", { class: "fields" });
    const linkResult = h("div", { class: "hint link-result" });
    const showLink = () => {
        const link = linkOf(c);
        linkResult.replaceChildren(link
            ? h("a", { href: link, target: "_blank", rel: "noreferrer" }, link)
            : !overrideOf(c).link && !c.ports.length ? "This container doesn't publish any ports, so there's nothing to link to" : "No link");
    };
    const setLink = (key, value) => { set(key, value); showLink(); };

    const showLinkDetails = () => {
        const o = overrideOf(c);
        linkDetails.replaceChildren();
        if (o.link === "custom") {
            linkDetails.append(field("URL", h("input", { type: "text", value: o.url || "", placeholder: "https://example.com", oninput: e => setLink("url", e.target.value) }), "{host} gets replaced with the server address"));
        } else if (o.link === "port" || !o.link && !c.defaults.url && c.ports.length) {
            const portSelect = c.ports.length
                ? select([["", `Automatic${c["default-port"] ? ` (${c["default-port"]})` : ""}`], ...c.ports.map(p => [String(p.public), p.public === p.private ? `${p.public}` : `${p.public} (${p.private} in the container)`])], String(o.port || ""), v => setLink("port", Number(v) || undefined))
                : h("input", { type: "number", min: 1, max: 65535, value: o.port || "", oninput: e => setLink("port", Number(e.target.value) || undefined) });
            linkDetails.append(
                field("Port", portSelect),
                field("Protocol", select([["", "Automatic"], ["http", "http"], ["https", "https"]], o.scheme || "", v => setLink("scheme", v))),
                field("Path", h("input", { type: "text", value: o.path || "", placeholder: "/admin", oninput: e => setLink("path", e.target.value) })),
            );
        }
        showLink();
    };

    const linkControl = select([
        ...c.defaults.url ? [["", "From the container's label"], ["port", "Server address and port"]] : [["", "Server address and port"]],
        ["custom", "Custom URL"], ["none", "No link"],
    ], c.defaults.url || o.link !== "port" ? o.link || "" : "", value => { set("link", value); showLinkDetails(); });
    showLinkDetails();

    return h("div", { class: "container-panel" },
        h("div", { class: "fields" },
            field("Display name", text("name", c.defaults.name)),
            field("Description", description),
            field("Icon", iconControl),
            field("Group", groupControl),
            field("Stack under", stackControl),
            field("Link", linkControl),
        ),
        linkDetails,
        linkResult,
        h("div", { class: "toggles" },
            toggle("Hide from the dashboard", valueOf(c, "hide"), v => { customizeFrom(c, "hide", v); refresh(); changed(); }),
            toggle("Open in the same tab", valueOf(c, "same-tab"), v => { customizeFrom(c, "same-tab", v); changed(); }),
        ),
        h("div", { class: "hint" }, `${c.name} · ${c.image}`),
        Object.keys(o).length > 0 && h("div", {}, button("Reset this container", () => {
            delete state.containers.containers[c.name];
            rerender();
        }, "quiet")),
    );
}

function containerRow(c) {
    const parent = stackParentOf(c);
    const children = inOrder(stackedUnder(c));
    const row = h("li", { class: "container-item" });
    const head = h("div", { class: "row" });
    const panel = h("div", {});
    const panelID = uniqueID();
    panel.id = panelID;

    const refresh = () => {
        const expanded = state.expandedContainers.has(c.name);
        row.classList.toggle("is-hidden", !!valueOf(c, "hide"));
        head.querySelector(".row-main").replaceChildren(
            iconImage(valueOf(c, "icon") || "si:docker"),
            h("span", { class: "row-text" },
                h("span", { class: "row-title" }, displayName(c)),
                h("span", { class: "row-detail" }, linkOf(c).replace(/^https?:\/\//, "") || "No link"),
            ),
            ...valueOf(c, "hide") ? [icon("hidden")] : [],
            h("span", { class: `state state-${c["status-icon"]}`, title: c.status }, c.state),
            h("span", { class: "row-chevron" }, icon("chevron")),
        );
        head.querySelector(".row-main").setAttribute("aria-expanded", expanded);
    };

    head.append(
        ...parent ? [] : [dragHandle(displayName(c))],
        h("button", {
            type: "button", class: "row-main", "aria-controls": panelID, onclick: () => {
                const { expandedContainers } = state;
                expandedContainers.has(c.name) ? expandedContainers.delete(c.name) : expandedContainers.add(c.name);
                showPanel();
                refresh();
            },
        }),
        ...parent ? [button("Unstack", () => { customizeFrom(c, "parent", ""); render(); changed(); }, "quiet")] : [],
    );

    const showPanel = () => panel.replaceChildren(...state.expandedContainers.has(c.name) ? [containerPanel(c, refresh)] : []);
    refresh();
    showPanel();

    row.item = c;
    row.append(head, panel, ...children.length ? [h("ul", { class: "stack", "aria-label": `Stacked under ${displayName(c)}` }, children.map(containerRow))] : []);
    return row;
}

function containersSection() {
    const { containers } = state;
    if (state.liveError) {
        return [h("div", { class: "card" }, h("h2", {}, "Containers can't be listed"), h("p", {}, state.liveError),
            button("Try again", async () => { await loadContainers(); render(); }, "primary"))];
    }

    const order = [];
    const listFor = group => sortable(
        h("ul", { class: "container-list", "data-empty": group ? "Drag containers here" : "Every container is in a group" }, inOrder(topLevel().filter(c => valueOf(c, "group") === group)).map(containerRow)),
        "containers",
        items => {
            items.forEach(c => customizeFrom(c, "group", group));
            order.push(...items.map(c => c.name));
        },
        () => {
            containers.sort = "manual";
            containers.order = order.splice(0);
            sortSelect.value = "manual";
            render();
            changed();
        },
    );

    const groupCard = name => {
        const input = h("input", {
            type: "text", class: "title-input", value: name, "aria-label": "Group name", onchange: e => {
                const to = e.target.value.trim();
                if (!to || to !== name && groupNames().includes(to)) {
                    toast(to ? "There's already a group with this name" : "Groups need a name", true);
                    e.target.value = name;
                    return;
                }
                renameGroup(name, to);
                render();
                changed();
            },
        });
        const card = h("li", { class: "card" },
            h("div", { class: "card-header" },
                dragHandle(name), input,
                iconButton("remove", `Delete group ${name}`, async () => {
                    if (!await confirmDialog(`Delete ${name}?`, "Its containers will stay, just without a group.", "Delete group")) return;
                    renameGroup(name, "");
                    render();
                    changed();
                }),
            ),
            listFor(name),
        );
        card.item = name;
        return card;
    };

    const sortSelect = select([["", "Problems first"], ["name", "Name"], ["manual", "My own order"]], containers.sort, value => {
        containers.sort = value;
        render();
        changed();
    });

    const stackByProject = () => {
        const projects = Map.groupBy(topLevel().filter(c => c.project && !stackedUnder(c).length), c => c.project);
        let count = 0;
        for (const [, members] of projects) {
            if (members.length < 2) continue;
            const main = members.find(c => linkOf(c)) || members[0];
            members.filter(c => c !== main).forEach(c => { customizeFrom(c, "parent", main.name); count++; });
        }
        toast(count ? `Stacked ${count} container${count > 1 ? "s" : ""}` : "There's nothing left to stack");
        render();
        changed();
    };

    const findIcons = async () => {
        let count = 0;
        try {
            for (const c of state.live.filter(c => !valueOf(c, "icon"))) {
                const suggestion = await suggestIcon(c);
                if (suggestion) { customize(c, "icon", suggestion); count++; }
            }
            toast(count ? `Found ${count} icon${count > 1 ? "s" : ""}` : "No matching icons found");
        } catch (e) { toast(e.message, true); }
        render();
        changed();
    };

    const groups = groupNames();
    const ungrouped = h("div", { class: "card" }, groups.length > 0 && h("div", { class: "card-header" }, h("h2", {}, "No group")), listFor(""));

    return [
        h("div", { class: "card" },
            h("div", { class: "fields" },
                field("Server address", h("input", {
                    type: "text", value: containers["server-address"], placeholder: `Automatic (now ${location.hostname})`,
                    onchange: e => { containers["server-address"] = e.target.value.trim().replace(/^https?:\/\//, "").replace(/\/.*$/, ""); render(); changed(); },
                }), "Combined with each container's port to make its link. Automatic uses the address you're visiting from."),
                field("Sort by", sortSelect),
            ),
            h("div", { class: "button-row" },
                button("Add group", () => promptForGroup(() => { render(); changed(); })),
                button("Stack by compose project", stackByProject),
                button("Find missing icons", findIcons),
            ),
        ),
        sortable(h("ul", { class: "cards" }, groups.map(groupCard)), "groups", items => containers.groups = items, changed),
        ungrouped,
    ];
}

/* Form fields */

function containersPicker(onpick) {
    const d = dialog("Add from containers");
    const chosen = new Set();
    const available = inOrder(state.live.filter(c => linkOf(c)));
    d.body.append(h("div", { class: "check-list" }, available.map(c => h("label", { class: "toggle" },
        h("input", { type: "checkbox", onchange: e => e.target.checked ? chosen.add(c) : chosen.delete(c) }),
        iconImage(valueOf(c, "icon") || "si:docker"), h("span", {}, displayName(c)),
    ))));
    if (!available.length) d.body.append(h("p", {}, state.liveError || "None of your containers have a link"));
    d.actions.append(button("Cancel", d.close), button("Add", () => { onpick(available.filter(c => chosen.has(c))); d.close(); }, "primary"));
}

function objectsField(object, key, label, options, onchange) {
    const wrapper = h("div", { class: "field" });
    const opened = new WeakSet();
    const sortGroup = uniqueID();
    const items = () => (object[key] ??= []);
    // Some lists allow for using just a string in place of an object
    const normalize = item => typeof item === "object" && item ? item : { [options.short || options.fields[0][0]]: item };

    const draw = () => {
        // Plain strings are only turned into objects while editing
        const list = items().map(normalize);
        const commit = updated => {
            object[key] = updated.map(i => options.short && Object.keys(i).length === 1 && options.short in i ? i[options.short] : i);
            onchange();
        };

        const draws = list.map(item => {
            const summaryText = h("span", { class: "row-text" });
            const summaryIcon = options.icon && h("span", { class: "summary-icon" });
            const refresh = () => {
                summaryText.textContent = item[options.title] || item[options.fallback] || `New ${options.item}`;
                summaryIcon?.replaceChildren(iconImage(item[options.icon]));
            };
            refresh();

            const details = h("details", { class: "object", open: opened.has(item), ontoggle: e => { if (e.target === details) details.open ? opened.add(item) : opened.delete(item); } },
                h("summary", {}, dragHandle(summaryText.textContent), summaryIcon, summaryText,
                    iconButton("remove", `Remove ${options.item}`, e => { e.preventDefault(); commit(list.filter(i => i !== item)); draw(); })),
                formFields(item, options.fields, () => { refresh(); commit(list); }),
            );
            details.item = item;
            return details;
        });

        const add = added => { added.forEach(i => added.length === 1 && opened.add(i)); object[key] = [...list, ...added]; onchange(); draw(added); };

        wrapper.replaceChildren(
            h("div", { class: "label" }, label),
            sortable(h("div", { class: "objects" }, draws), sortGroup, commit),
            h("div", { class: "button-row" },
                button(`Add ${options.item}`, () => add([clone(options.defaults) || {}])),
                options.fromContainers && button("Add from containers", () => containersPicker(chosen => add(chosen.map(c => {
                    const item = { title: displayName(c), url: linkOf(c) };
                    if (valueOf(c, "icon")) item.icon = valueOf(c, "icon");
                    return item;
                })))),
            ),
        );
    };

    draw();
    return wrapper;
}

function formField(object, [key, label, type, options = {}], onchange) {
    const set = value => { setOrDelete(object, key, value); onchange(); };
    const value = object[key];
    const props = { placeholder: options.placeholder || "" };

    switch (type) {
        case "bool":
            return toggle(label, value === true, set);
        case "number":
            return field(label, h("input", { type: "number", step: "any", value: value ?? "", ...props, oninput: e => set(e.target.value === "" ? undefined : Number(e.target.value)) }), options.hint);
        case "numbers":
            return field(label, h("input", { type: "text", value: (value || []).join(", "), ...props, oninput: e => { const n = e.target.value.split(/[\s,]+/).filter(v => /^\d+$/.test(v)).map(Number); set(n.length ? n : undefined); } }), options.hint);
        case "select":
            return field(label, select(options.options, value ?? "", set), options.hint);
        case "list":
            return field(label, h("textarea", { rows: 4, ...props, oninput: e => set(e.target.value.split("\n").map(v => v.trim()).filter(Boolean)) , value: (value || []).join("\n") }), options.hint || "One per line");
        case "map":
            return field(label, h("textarea", {
                rows: 3, value: Object.entries(value || {}).map(([k, v]) => `${k}: ${typeof v === "object" ? JSON.stringify(v) : v}`).join("\n"),
                oninput: e => {
                    const entries = e.target.value.split("\n").map(l => l.match(/^\s*([^:]+?)\s*:\s*(.*?)\s*$/)).filter(Boolean).map(([, k, v]) => {
                        // Lists of values
                        try { if (v.startsWith("[")) return [k, JSON.parse(v)]; } catch {}
                        return [k, v];
                    });
                    set(entries.length ? Object.fromEntries(entries) : undefined);
                },
            }), options.hint);
        case "code":
            return field(label, h("textarea", { class: "code", rows: 10, spellcheck: "false", value: value ?? "", oninput: e => set(e.target.value) }), options.hint);
        case "color": {
            return field(label, colorInput(value, options.fallback || "43 50 70", set), options.hint);
        }
        case "icon": {
            const preview = h("span", { class: "icon-preview" }, iconImage(value));
            const input = h("input", { type: "text", value: value ?? "", placeholder: "None", oninput: e => { set(e.target.value.trim()); preview.replaceChildren(iconImage(e.target.value.trim())); } });
            return field(label, h("div", { class: "input-row" }, preview, input, button("Choose", () => pickIcon({
                current: input.value, search: object.title, uploads: state.server.icons,
                onpick: v => { input.value = v; set(v); preview.replaceChildren(iconImage(v)); },
            }))));
        }
        case "image": {
            const preview = h("span", { class: "icon-preview" }, iconImage(value));
            const input = h("input", { type: "text", value: value ?? "", placeholder: "Default", oninput: e => { set(e.target.value.trim()); preview.replaceChildren(iconImage(e.target.value.trim())); } });
            return field(label, h("div", { class: "input-row" }, preview, input, button("Upload", () => filePicker(async file => {
                try {
                    const name = await uploadImage(file);
                    if (!state.server.icons.includes(name)) state.server.icons.push(name);
                    input.value = `/user-icons/${name}`;
                    set(input.value);
                    preview.replaceChildren(iconImage(input.value));
                } catch (e) { toast(e.message, true); }
            }))), options.hint);
        }
        case "state":
            return field(label, select([["", "All containers"], ["running", "Running only"], ["stopped", "Stopped only"]],
                object["running-only"] ? "running" : object["stopped-only"] ? "stopped" : "",
                v => { setOrDelete(object, "running-only", v === "running"); setOrDelete(object, "stopped-only", v === "stopped"); onchange(); }));
        case "container-group":
            return field(label, select([["", "All groups"], ...groupNames().map(g => [g, g])], value ?? "", set));
        case "objects":
            return objectsField(object, key, label, options, onchange);
        case "widgets": {
            const wrapper = h("div", { class: "field" });
            const draw = () => wrapper.replaceChildren(h("div", { class: "label" }, label), widgetList(object[key] ??= [], items => { object[key] = items; onchange(); }, draw, uniqueID(), true));
            draw();
            return wrapper;
        }
        default: {
            const list = options.suggestions && h("datalist", { id: uniqueID() }, options.suggestions.map(s => h("option", { value: s })));
            const input = h("input", { type: type === "password" ? "password" : "text", autocomplete: "off", list: list?.id, value: value ?? "", ...props, oninput: e => set(e.target.value) });
            const result = field(label, input, options.hint);
            if (list) result.append(list);
            return result;
        }
    }
}

function formFields(object, fields, onchange) {
    const full = ["objects", "widgets", "code"];
    const toggles = fields.filter(f => f[2] === "bool");
    return h("div", { class: "form" },
        h("div", { class: "fields" }, fields.filter(f => f[2] !== "bool" && !full.includes(f[2])).map(f => formField(object, f, onchange))),
        fields.filter(f => full.includes(f[2])).map(f => formField(object, f, onchange)),
        toggles.length > 0 && h("div", { class: "toggles" }, toggles.map(f => formField(object, f, onchange))),
    );
}

/* Widgets */

const typeOf = widget => widgetTypes[widget.type] || { name: widget.type || "Included from another file", fields: [] };

function editWidget(original, onsave, isNew) {
    let widget = clone(original);
    const type = typeOf(widget);
    const d = dialog(isNew ? `Add ${type.name.toLowerCase()}` : type.name, { wide: true });
    let yaml = null;

    const modeButton = button("Edit as YAML", async () => {
        d.error("");
        try {
            if (yaml === null) {
                const textarea = h("textarea", { class: "code", rows: 18, spellcheck: "false", "aria-label": "Widget as YAML", value: (await api("POST", "/convert", { json: withoutIDs(widget) })).yaml });
                yaml = textarea;
                d.body.replaceChildren(textarea);
            } else {
                await applyYAML();
                yaml = null;
                drawForm();
            }
            modeButton.textContent = yaml === null ? "Edit as YAML" : "Back to the form";
        } catch (e) { d.error(e.message); }
    }, "quiet");

    const applyYAML = async () => {
        const id = widget.$id;
        const parsed = (await api("POST", "/convert", { yaml: yaml.value })).json;
        if (!widgetTypes[parsed.type] && parsed.type !== widget.type) throw new Error(`There's no widget with the type “${parsed.type ?? ""}”`);
        widget = id === undefined ? parsed : { $id: id, ...parsed };
    };

    const drawForm = () => {
        const hasTitle = !["group", "split-column"].includes(widget.type);
        d.body.replaceChildren(
            ...hasTitle ? [formFields(widget, commonFields.slice(0, 1), () => {})] : [],
            formFields(widget, typeOf(widget).fields, () => {}),
            h("details", { class: "more" }, h("summary", {}, "More options"), formFields(widget, commonFields.slice(1), () => {})),
        );
    };

    drawForm();
    d.actions.append(modeButton, h("span", { class: "spacer" }), button("Cancel", d.close), button(isNew ? "Add widget" : "Done", async () => {
        d.error("");
        try {
            if (yaml !== null) await applyYAML();
            onsave(widget);
            d.close();
        } catch (e) { d.error(e.message); }
    }, "primary"));
}

function addWidget(onadd, isNested) {
    const d = dialog("Add a widget", { wide: true });
    d.body.append(h("div", { class: "widget-types" }, Object.entries(widgetTypes)
        .filter(([, t]) => !t.hidden && !(isNested && t.container))
        .map(([type, t]) => h("button", {
            type: "button", class: "widget-type", onclick: () => {
                d.close();
                editWidget({ type, ...clone(t.defaults) }, onadd, true);
            },
        }, h("span", { class: "row-title" }, t.name), h("span", { class: "row-detail" }, t.description)))));
}

function widgetList(widgets, set, redraw, sortGroup, isNested) {
    const update = items => { set(items); redraw(); };

    const cards = widgets.map((widget, index) => {
        const type = typeOf(widget);
        const title = widget.title || type.name;
        const edit = () => editWidget(widget, updated => update(widgets.map(w => w === widget ? updated : w)));
        const card = h("li", { class: "row widget-card" },
            dragHandle(title),
            h("button", { type: "button", class: "row-main", onclick: edit, disabled: !widget.type },
                h("span", { class: "row-text" }, h("span", { class: "row-title" }, title), title !== type.name && h("span", { class: "row-detail" }, type.name)),
                icon("edit")),
            iconButton("copy", `Duplicate ${title}`, () => update(widgets.toSpliced(index + 1, 0, withoutIDs(widget)))),
            iconButton("remove", `Remove ${title}`, () => update(widgets.filter(w => w !== widget))),
        );
        card.item = widget;
        return card;
    });

    return h("div", {},
        sortable(h("ul", { class: "widget-list", "data-empty": "No widgets yet" }, cards), sortGroup, set, redraw),
        button("Add widget", () => addWidget(w => update([...widgets, w]), isNested), "wide"),
    );
}

/* Tabs */

const columnLayouts = [["full"], ["small", "full"], ["full", "small"], ["full", "full"], ["small", "full", "small"], ["small", "full", "full"], ["full", "full", "small"], ["full", "small", "small"], ["small", "small", "full"], ["full", "small", "full"]];

function addTab() {
    const d = dialog("Add a tab");
    const name = h("input", { type: "text", placeholder: "Media", onkeydown: e => e.key === "Enter" && create() });
    let start = "all";
    const startSelect = select([
        ["all", "All containers"], ["running", "Running containers"], ["stopped", "Stopped containers"],
        ...groupNames().map(g => [`group:${g}`, `Containers in ${g}`]), ["monitor", "Links to services"], ["empty", "Nothing"],
    ], start, v => start = v);

    const create = () => {
        const title = name.value.trim();
        if (!title) return d.error("Give the tab a name");

        const widget = { type: "docker-containers", title, "format-container-names": true };
        if (start === "running") widget["running-only"] = true;
        if (start === "stopped") widget["stopped-only"] = true;
        if (start.startsWith("group:")) widget.category = start.slice(6);
        const widgets = start === "empty" ? [] : start === "monitor" ? [{ type: "monitor", title, sites: [] }] : [widget];

        const page = { name: title, width: "slim", columns: [{ size: "full", widgets }] };
        const taken = [...pages().filter(isEditablePage).map(slugOf), "settings", "login", "logout", ""];
        if (taken.includes(slugOf(page))) {
            let n = 2;
            const base = slugOf(page) || "tab";
            while (taken.includes(`${base}-${n}`)) n++;
            page.slug = `${base}-${n}`;
        }

        state.config.pages = [...pages(), page];
        state.selectedPage = page;
        d.close();
        render();
        changed();
    };

    d.body.append(field("Name", name), field("Start with", startSelect));
    d.actions.append(button("Cancel", d.close), button("Add tab", create, "primary"));
    name.focus();
}

function setLayout(page, sizes) {
    const columns = page.columns;
    const removed = columns.slice(sizes.length).flatMap(c => c.widgets || []);
    page.columns = sizes.map((size, i) => columns[i] ? { ...columns[i], size } : { size, widgets: [] });
    if (removed.length) {
        const last = page.columns.at(-1);
        last.widgets = [...last.widgets || [], ...removed];
    }
}

function pageEditor(page) {
    const rerender = () => { render(); changed(); };
    const layouts = columnLayouts.filter(l => page.width !== "slim" || l.length < 3);
    const current = page.columns.map(c => c.size).join();

    const name = h("input", { type: "text", value: page.name ?? "", oninput: e => { page.name = e.target.value; slug.placeholder = slugOf({ name: page.name }); changed(); drawTabs(); } });
    const slug = h("input", { type: "text", value: page.slug ?? "", placeholder: slugOf({ name: page.name }), oninput: e => { setOrDelete(page, "slug", slugOf({ slug: "", name: e.target.value })); changed(); drawTabs(); } });

    return h("div", { class: "card" },
        h("div", { class: "fields" },
            field("Name", name),
            field("Address", slug, "What comes after the / in the URL"),
            field("Width", select([["slim", "Narrow"], ["", "Normal"], ["wide", "Wide"]], page.width === "default" ? "" : page.width ?? "", v => {
                setOrDelete(page, "width", v);
                if (v === "slim" && page.columns.length > 2) setLayout(page, ["full", "small"]);
                rerender();
            })),
        ),
        h("div", { class: "field" },
            h("div", { class: "label" }, "Columns"),
            h("div", { class: "layouts" }, layouts.map(l => h("button", {
                type: "button", class: "layout", "aria-pressed": String(l.join() === current), "aria-label": l.join(", "), title: l.join(", "),
                onclick: () => { setLayout(page, l); rerender(); },
            }, l.map(size => h("span", { class: size }))))),
        ),
        page["head-widgets"]?.length > 0 && h("div", { class: "field" },
            h("div", { class: "label" }, "Above the columns"),
            widgetList(page["head-widgets"], items => setOrDelete(page, "head-widgets", items.length ? items : undefined), rerender, "page-widgets")),
        h("div", { class: "columns" }, page.columns.map((column, i) => h("div", { class: `column column-${column.size}` },
            page.columns.length > 1 && h("div", { class: "label" }, `Column ${i + 1}`),
            widgetList(column.widgets || [], items => column.widgets = items, rerender, "page-widgets"),
        ))),
        h("details", { class: "more" }, h("summary", {}, "More options"), h("div", { class: "toggles" },
            [["center-vertically", "Center vertically"], ["hide-desktop-navigation", "Hide the navigation on desktop"], ["show-mobile-header", "Show the name at the top on mobile"]]
                .map(([key, label]) => toggle(label, page[key], v => { setOrDelete(page, key, v); changed(); })),
            !page["head-widgets"]?.length && button("Add a widget above the columns", () => addWidget(w => { page["head-widgets"] = [w]; rerender(); })),
        )),
    );
}

let drawTabs = () => {};

function tabsSection() {
    if (state.server["pages-locked"]) {
        return [h("div", { class: "card" }, h("h2", {}, "Your tabs are in another file"), h("p", {}, "The config includes them from elsewhere, so they can only be changed there."))];
    }

    if (!pages().includes(state.selectedPage)) state.selectedPage = pages().find(isEditablePage) || null;

    const list = sortable(h("ul", { class: "tab-list" }), "pages", items => state.config.pages = items, () => { drawTabs(); changed(); });

    drawTabs = () => list.replaceChildren(...pages().map(page => {
        const editable = isEditablePage(page);
        const isHome = page === state.homePage;
        const title = editable ? page.name || "Untitled" : "Included from another file";
        const row = h("li", { class: `row${page === state.selectedPage ? " selected" : ""}` },
            dragHandle(title),
            h("button", {
                type: "button", class: "row-main", disabled: !editable, "aria-pressed": String(page === state.selectedPage),
                onclick: () => { state.selectedPage = page; render(); },
            }, h("span", { class: "row-text" }, h("span", { class: "row-title" }, title), editable && h("span", { class: "row-detail" }, `/${slugOf(page)}`))),
            editable && h("button", {
                type: "button", class: `button quiet home-button${isHome ? " is-home" : ""}`, "aria-pressed": String(isHome),
                title: isHome ? "This is what opens first" : "Open this tab first", onclick: () => { state.homePage = page; drawTabs(); changed(); },
            }, icon("home"), isHome ? "Home" : "Set as home"),
            iconButton("remove", `Delete ${title}`, async () => {
                if (pages().length === 1) return toast("There has to be at least one tab", true);
                if (!await confirmDialog(`Delete ${title}?`, "The tab and its widgets will be gone once you save.", "Delete tab")) return;
                state.config.pages = pages().filter(p => p !== page);
                if (isHome) state.homePage = pages()[0];
                render();
                changed();
            }, editable ? {} : { disabled: true }),
        );
        row.item = page;
        return row;
    }));
    drawTabs();

    return [
        h("div", { class: "card" }, list, button("Add tab", addTab, "wide")),
        state.selectedPage && pageEditor(state.selectedPage),
    ];
}

/* Appearance */

function previewTheme() {
    const theme = state.config.theme || {};
    const root = document.documentElement;
    const set = (name, value) => value ? root.style.setProperty(name, value) : root.style.removeProperty(name);
    const parts = value => value?.match(/[\d.]+/g);
    const hsl = value => value && `hsl(${parts(value)[0]}, ${parts(value)[1]}%, ${parts(value)[2]}%)`;
    const background = parts(theme["background-color"] || "240 8 9");

    root.dataset.scheme = theme.light ? "light" : "dark";
    set("--bgh", background[0]);
    set("--bgs", `${background[1]}%`);
    set("--bgl", `${background[2]}%`);
    set("--cm", String(theme["contrast-multiplier"] || 1));
    set("--tsm", String(theme["text-saturation-multiplier"] || 1));
    set("--color-primary", hsl(theme["primary-color"] || "43 50 70"));
    set("--color-positive", hsl(theme["positive-color"] || theme["primary-color"] || "43 50 70"));
    set("--color-negative", hsl(theme["negative-color"] || "0 70 70"));
}

function appearanceSection() {
    const theme = state.config.theme ??= {};
    const branding = state.config.branding ??= {};
    const themeKeys = ["light", "background-color", "primary-color", "positive-color", "negative-color", "contrast-multiplier", "text-saturation-multiplier"];
    const themeChanged = () => { previewTheme(); changed(); };

    const color = (key, label, fallback) => field(label, colorInput(theme[key], fallback, v => { setOrDelete(theme, key, v); themeChanged(); }));
    const slider = (key, label) => {
        const output = h("output", {}, String(theme[key] || 1));
        return field(label, h("div", { class: "input-row" }, h("input", {
            type: "range", min: 0.5, max: 2, step: 0.1, value: theme[key] || 1,
            oninput: e => { const v = Number(e.target.value); output.value = v; setOrDelete(theme, key, v === 1 ? undefined : v); themeChanged(); },
        }), output));
    };

    const presets = h("div", { class: "presets" }, Object.entries(themePresets).map(([name, preset]) => {
        const [background, primary] = [preset["background-color"] || "240 8 9", preset["primary-color"] || "43 50 70"].map(hslToHex);
        return h("button", {
            type: "button", class: "preset", style: `--preset-background: ${background}; --preset-primary: ${primary}; --preset-text: ${preset.light ? "#222" : "#ddd"}`,
            onclick: () => { themeKeys.forEach(k => delete theme[k]); Object.assign(theme, preset); themeChanged(); render(); },
        }, name);
    }));

    return [
        h("div", { class: "card" },
            h("h2", {}, "Theme"),
            presets,
            h("div", { class: "fields" },
                color("background-color", "Background", "240 8 9"),
                color("primary-color", "Accent", "43 50 70"),
                color("positive-color", "Good", theme["primary-color"] || "43 50 70"),
                color("negative-color", "Bad", "0 70 70"),
                slider("contrast-multiplier", "Contrast"),
                slider("text-saturation-multiplier", "Text saturation"),
            ),
            h("div", { class: "toggles" },
                toggle("Light background", theme.light, v => { setOrDelete(theme, "light", v); themeChanged(); }),
                toggle("Hide the theme picker", theme["disable-picker"], v => { setOrDelete(theme, "disable-picker", v); changed(); }),
            ),
        ),
        h("div", { class: "card" },
            h("h2", {}, "Branding"),
            formFields(branding, [
                ["app-name", "App name", "text", { placeholder: "Glance" }],
                ["logo-text", "Logo text", "text", { placeholder: "Use the logo" }],
                ["logo-url", "Logo", "image"],
                ["favicon-url", "Browser tab icon", "image"],
                ["app-icon-url", "Home screen icon", "image", { hint: "A 512×512 PNG, used when installed on a phone" }],
                ["custom-footer", "Footer HTML", "text", { placeholder: "Default" }],
                ["hide-footer", "Hide the footer", "bool"],
            ], changed),
        ),
        h("div", { class: "card" },
            h("h2", {}, "Custom CSS"),
            formFields(theme, [["custom-css", "Applied to every tab", "code"]], changed),
            formFields(theme, [["custom-css-file", "Or load it from", "text", { placeholder: "/assets/style.css" }]], changed),
        ),
    ];
}

/* Login */

function loginSection() {
    const { users } = state.server;

    const run = async request => {
        try {
            const server = await request();
            // Anything else that's still unsaved stays as it is
            Object.assign(state.server, { revision: server.revision, users: server.users, raw: server.raw, backups: server.backups });
            toast("Saved");
            render();
            return true;
        } catch (e) { toast(e.message, true); }
    };

    const username = h("input", { type: "text", autocomplete: "username" });
    const password = h("input", { type: "password", autocomplete: "new-password" });
    const submit = async e => {
        e.preventDefault();
        const isFirst = users.length === 0;
        if (isFirst && changedParts().length) return toast("Save your other changes first, you'll be asked to log in after this", true);
        if (await run(() => api("POST", "/users", { username: username.value.trim(), password: password.value })) && isFirst) {
            location.href = `${pageData.baseURL}/login`;
        }
    };

    return [h("div", { class: "card" },
        h("h2", {}, users.length ? "Users" : "No login needed"),
        users.length === 0 && h("p", {}, "Anyone who can open this dashboard can also change it. Add a user to require logging in."),
        users.length > 0 && h("ul", { class: "user-list" }, users.map(name => h("li", { class: "row" }, h("span", { class: "row-text" }, name), button("Remove", async () => {
            const message = users.length === 1 ? "This is the only user, so anyone will be able to open and change the dashboard." : "They'll be logged out.";
            if (await confirmDialog(`Remove ${name}?`, message, "Remove user")) run(() => api("DELETE", `/users/${encodeURIComponent(name)}`));
        }, "quiet")))),
        h("form", { class: "form", onsubmit: submit },
            h("div", { class: "fields" }, field("Username", username), field("Password", password, users.length ? "Use an existing username to change its password" : "At least 6 characters")),
            h("div", {}, h("button", { type: "submit", class: "button primary" }, users.length ? "Save user" : "Require login")),
        ),
        h("p", { class: "hint" }, "Forgot your password? Remove the auth section from glance.yml and the login is gone."),
    )];
}

/* Config file */

function fileSection() {
    const textarea = h("textarea", { class: "code", rows: 30, spellcheck: "false", "aria-label": "Config file", value: state.server.raw });
    const error = h("div", { class: "dialog-error", role: "alert" });

    const saveFile = button("Save file", async () => {
        error.textContent = "";
        try {
            setServerState(await api("PUT", "/raw", { revision: state.server.revision, contents: textarea.value }));
            toast("Saved");
            render();
            changed();
        } catch (e) { error.textContent = e.message; }
    }, "primary");

    const backups = select([["", "Restore a previous version…"], ...state.server.backups.map(name => {
        const [, y, mo, d, hr, mi, s] = name.match(/(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)/) || [];
        return [name, y ? `${y}-${mo}-${d} ${hr}:${mi}:${s}` : name];
    })], "", async name => {
        if (!name) return;
        error.textContent = "";
        try {
            textarea.value = (await api("GET", `/backups/${name}`)).contents;
            toast("Loaded, save the file to restore it");
        } catch (e) { error.textContent = e.message; }
    });
    backups.setAttribute("aria-label", "Previous versions");

    const blocked = changedParts().length > 0;
    saveFile.disabled = blocked;

    return [h("div", { class: "card" },
        h("h2", {}, "glance.yml"),
        h("p", {}, blocked ? "Save or discard your other changes before editing the file." : "Everything from the other sections ends up in here. It gets checked before being saved, and the previous version is kept."),
        textarea, error,
        h("div", { class: "button-row" }, saveFile, state.server.backups.length > 0 && backups),
    )];
}

/* Navigation */

const sections = {
    "tabs": ["Tabs", tabsSection],
    "containers": ["Containers", containersSection],
    "appearance": ["Appearance", appearanceSection],
    "login": ["Login", loginSection],
    "file": ["Config file", fileSection],
};

function currentSection() {
    const [name, argument] = location.hash.slice(1).split("/");
    return [sections[name] ? name : "tabs", argument && decodeURIComponent(argument)];
}

function render() {
    const [name] = currentSection();
    nav.replaceChildren(...Object.entries(sections).map(([key, [label]]) =>
        h("a", { href: `#${key}`, class: key === name ? "current" : "", "aria-current": key === name ? "page" : undefined }, label)));
    const scroll = scrollY;
    content.replaceChildren(...sections[name][1]().filter(Boolean));
    scrollTo({ top: scroll, behavior: "instant" });
}

function navigate() {
    const [name, argument] = currentSection();
    if (name === "tabs" && argument) state.selectedPage = pages().find(p => isEditablePage(p) && slugOf(p) === argument) || state.selectedPage;
    render();
    scrollTo({ top: 0, behavior: "instant" });
}

addEventListener("hashchange", navigate);

try {
    const [server] = await Promise.all([api("GET", ""), loadContainers()]);
    setServerState(server);
    navigate();
} catch (e) {
    content.replaceChildren(h("div", { class: "card" }, h("h2", {}, "Settings could not be loaded"), h("p", {}, e.message)));
}
