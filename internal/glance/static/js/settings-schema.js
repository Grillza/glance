// Describes the options of each widget so that forms can be generated for them.
// [key, label, type, extra], anything not listed here remains editable as YAML.

const limit = ["limit", "Maximum items", "number"];
const collapse = ["collapse-after", "Collapse after", "number", { hint: "Items shown before “show more”, -1 to never collapse" }];
const hourFormat = ["hour-format", "Clock", "select", { options: [["", "Default"], ["12h", "12 hour"], ["24h", "24 hour"]] }];
const sameTab = ["same-tab", "Open in the same tab", "bool"];
const insecure = ["allow-insecure", "Allow invalid certificates", "bool"];
const map = (key, label) => [key, label, "map", { hint: "One per line, as name: value" }];

export const commonFields = [
    ["title", "Title", "text", { placeholder: "Default" }],
    ["title-url", "Title link", "text", { placeholder: "https://" }],
    ["cache", "Refresh every", "text", { placeholder: "Default, or for example 30s, 5m, 1h" }],
    ["css-class", "CSS class", "text"],
    ["hide-header", "Hide the header", "bool"],
];

export const widgetTypes = {
    "docker-containers": {
        name: "Docker containers",
        description: "Your containers, with the names, icons and groups from the Containers section",
        defaults: { title: "Containers", "format-container-names": true },
        fields: [
            [null, "Show", "state"],
            ["category", "Only from group", "container-group"],
            ["hide-groups", "Don't split into groups", "bool"],
            ["format-container-names", "Tidy up names without a display name", "bool"],
            ["hide-by-default", "Hide containers unless set to be shown", "bool"],
            ["sock-path", "Docker socket", "text", { placeholder: "/var/run/docker.sock" }],
        ],
    },
    "monitor": {
        name: "Monitor",
        description: "Links to services along with whether they're up",
        defaults: { title: "Services", sites: [] },
        fields: [
            ["sites", "Services", "objects", {
                fromContainers: true, item: "service", title: "title", icon: "icon",
                fields: [
                    ["title", "Name", "text"],
                    ["url", "Link", "text", { placeholder: "http://" }],
                    ["icon", "Icon", "icon"],
                    ["check-url", "URL to check", "text", { placeholder: "Same as the link" }],
                    ["timeout", "Timeout", "text", { placeholder: "3s" }],
                    ["alt-status-codes", "Other status codes that mean OK", "numbers", { placeholder: "401, 403" }],
                    sameTab, insecure,
                ],
            }],
            ["style", "Style", "select", { options: [["", "Normal"], ["compact", "Compact"]] }],
            ["show-failing-only", "Only show services that are down", "bool"],
        ],
    },
    "bookmarks": {
        name: "Bookmarks",
        description: "Groups of links",
        defaults: { groups: [{ title: "Links", links: [] }] },
        fields: [
            ["groups", "Groups", "objects", {
                item: "group", title: "title",
                fields: [
                    ["title", "Title", "text"],
                    ["color", "Color", "color"],
                    ["links", "Links", "objects", {
                        fromContainers: true, item: "link", title: "title", icon: "icon",
                        fields: [["title", "Name", "text"], ["url", "Link", "text", { placeholder: "https://" }], ["icon", "Icon", "icon"], ["description", "Description", "text"]],
                    }],
                    sameTab,
                    ["hide-arrow", "Hide the arrow", "bool"],
                ],
            }],
        ],
    },
    "search": {
        name: "Search",
        description: "Search box for the web",
        fields: [
            ["search-engine", "Search engine", "text", { placeholder: "duckduckgo", suggestions: ["duckduckgo", "google", "bing", "brave", "kagi", "perplexity", "startpage"], hint: "A name, or a URL with {QUERY} in it" }],
            ["placeholder", "Placeholder", "text"],
            ["autofocus", "Focus when opening the tab", "bool"],
            ["new-tab", "Open results in a new tab", "bool"],
            ["bangs", "Shortcuts", "objects", { item: "shortcut", title: "title", fields: [["title", "Name", "text"], ["shortcut", "Shortcut", "text", { placeholder: "!yt" }], ["url", "URL", "text", { placeholder: "https://example.com/?q={QUERY}" }]] }],
        ],
    },
    "server-stats": {
        name: "Server stats",
        description: "CPU, memory and disk usage",
        defaults: { servers: [{ type: "local", name: "Server" }] },
        fields: [["servers", "Servers", "objects", {
            item: "server", title: "name", defaults: { type: "local" },
            fields: [["name", "Name", "text"], ["type", "Type", "select", { options: [["local", "This server"], ["remote", "Remote, through glance-agent"]] }], ["url", "Agent URL", "text"], ["token", "Agent token", "text"], ["hide-swap", "Hide swap", "bool"]],
        }]],
    },
    "clock": {
        name: "Clock",
        description: "Time here and in other timezones",
        fields: [hourFormat, ["timezones", "Other timezones", "objects", { item: "timezone", title: "timezone", fields: [["timezone", "Timezone", "text", { placeholder: "Europe/London" }], ["label", "Label", "text"]] }]],
    },
    "calendar": {
        name: "Calendar",
        description: "The current month",
        fields: [["first-day-of-week", "First day of the week", "select", { options: [["", "Monday"], ...["tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"].map(d => [d, d[0].toUpperCase() + d.slice(1)])] }]],
    },
    "weather": {
        name: "Weather",
        description: "Today's forecast",
        defaults: { location: "London, United Kingdom" },
        fields: [["location", "Location", "text", { placeholder: "London, United Kingdom" }], ["units", "Units", "select", { options: [["", "Metric"], ["imperial", "Imperial"]] }], hourFormat, ["show-area-name", "Show the area name", "bool"], ["hide-location", "Hide the location", "bool"]],
    },
    "to-do": {
        name: "To-do",
        description: "A list kept in this browser",
        fields: [["id", "List ID", "text", { hint: "Lists with different IDs are kept separate" }]],
    },
    "rss": {
        name: "RSS",
        description: "Articles from feeds",
        defaults: { feeds: [] },
        fields: [
            ["feeds", "Feeds", "objects", { item: "feed", title: "title", fallback: "url", fields: [["url", "Feed URL", "text"], ["title", "Name", "text", { placeholder: "From the feed" }], ["limit", "Maximum items", "number"], ["hide-categories", "Hide categories", "bool"], ["hide-description", "Hide descriptions", "bool"]] }],
            ["style", "Style", "select", { options: [["", "List"], ["detailed-list", "Detailed list"], ["horizontal-cards", "Cards"], ["horizontal-cards-2", "Cards with image backgrounds"]] }],
            limit, collapse,
            ["single-line-titles", "Keep titles to a single line", "bool"],
            ["preserve-order", "Keep the order of the feed", "bool"],
        ],
    },
    "videos": {
        name: "YouTube videos",
        description: "Latest uploads from channels",
        defaults: { channels: [] },
        fields: [
            ["channels", "Channel IDs", "list", { hint: "One per line, they start with UC" }],
            ["playlists", "Playlist IDs", "list"],
            ["style", "Style", "select", { options: [["", "Cards"], ["vertical-list", "List"], ["grid-cards", "Grid"]] }],
            limit,
            ["collapse-after", "Collapse list after", "number"],
            ["collapse-after-rows", "Collapse grid after rows", "number"],
            ["include-shorts", "Include shorts", "bool"],
        ],
    },
    "reddit": {
        name: "Reddit",
        description: "Posts from a subreddit",
        defaults: { subreddit: "selfhosted" },
        fields: [
            ["subreddit", "Subreddit", "text"],
            ["style", "Style", "select", { options: [["", "List"], ["horizontal-cards", "Horizontal cards"], ["vertical-cards", "Vertical cards"]] }],
            ["sort-by", "Sort by", "select", { options: [["", "Hot"], ["new", "New"], ["top", "Top"], ["rising", "Rising"]] }],
            ["top-period", "Top of", "select", { options: [["", "Day"], ["hour", "Hour"], ["week", "Week"], ["month", "Month"], ["year", "Year"], ["all", "All time"]] }],
            limit, collapse,
            ["show-thumbnails", "Show thumbnails", "bool"],
            ["show-flairs", "Show flairs", "bool"],
        ],
    },
    "hacker-news": {
        name: "Hacker News",
        description: "Posts from Hacker News",
        fields: [["sort-by", "Sort by", "select", { options: [["", "Top"], ["new", "New"], ["best", "Best"]] }], limit, collapse],
    },
    "lobsters": {
        name: "Lobsters",
        description: "Posts from Lobsters",
        fields: [["sort-by", "Sort by", "select", { options: [["", "Hot"], ["new", "New"]] }], ["tags", "Tags", "list"], ["instance-url", "Instance", "text", { placeholder: "https://lobste.rs/" }], limit, collapse],
    },
    "markets": {
        name: "Markets",
        description: "Stocks, crypto and currencies",
        defaults: { markets: [{ symbol: "BTC-USD", name: "Bitcoin" }] },
        fields: [
            ["markets", "Symbols", "objects", { item: "symbol", title: "name", fallback: "symbol", fields: [["symbol", "Yahoo Finance symbol", "text"], ["name", "Name", "text"], ["symbol-link", "Symbol link", "text"], ["chart-link", "Chart link", "text"]] }],
            ["sort-by", "Sort by", "select", { options: [["", "As listed"], ["change", "Change"], ["absolute-change", "Size of change"]] }],
        ],
    },
    "releases": {
        name: "Releases",
        description: "Latest versions of projects",
        defaults: { repositories: [] },
        fields: [
            ["repositories", "Repositories", "objects", { item: "repository", title: "repository", short: "repository", fields: [["repository", "Repository", "text", { placeholder: "owner/name", hint: "Prefix with gitlab:, dockerhub: or codeberg: when not on GitHub" }], ["include-prereleases", "Include pre-releases", "bool"]] }],
            ["token", "GitHub token", "text"], limit, collapse,
            ["show-source-icon", "Show where it's from", "bool"],
        ],
    },
    "repository": {
        name: "Repository",
        description: "Issues and pull requests of a GitHub project",
        defaults: { repository: "glanceapp/glance" },
        fields: [["repository", "Repository", "text", { placeholder: "owner/name" }], ["token", "GitHub token", "text"], ["pull-requests-limit", "Pull requests", "number"], ["issues-limit", "Issues", "number"], ["commits-limit", "Commits", "number"]],
    },
    "dns-stats": {
        name: "DNS stats",
        description: "Pi-hole, AdGuard Home or Technitium",
        defaults: { service: "pihole-v6", url: "http://" },
        fields: [
            ["service", "Service", "select", { options: [["pihole-v6", "Pi-hole 6 or newer"], ["pihole", "Pi-hole 5"], ["adguard", "AdGuard Home"], ["technitium", "Technitium"]] }],
            ["url", "URL", "text"], ["username", "Username", "text"], ["password", "Password", "password"], ["token", "API token", "password"], hourFormat,
            ["hide-graph", "Hide the graph", "bool"], ["hide-top-domains", "Hide top blocked domains", "bool"], insecure,
        ],
    },
    "twitch-channels": {
        name: "Twitch channels",
        description: "Which channels are live",
        defaults: { channels: [] },
        fields: [["channels", "Channels", "list"], ["sort-by", "Sort by", "select", { options: [["", "Viewers"], ["live", "Live first"]] }], collapse],
    },
    "twitch-top-games": {
        name: "Twitch top games",
        description: "Most watched games on Twitch",
        fields: [["exclude", "Exclude", "list", { hint: "The name as used in the URL, one per line" }], limit, collapse],
    },
    "change-detection": {
        name: "Change detection",
        description: "Watches from changedetection.io",
        fields: [["instance-url", "Instance", "text"], ["token", "API token", "password"], ["watches", "Watch IDs", "list", { hint: "Leave empty for all" }], limit, collapse],
    },
    "iframe": {
        name: "Embedded page",
        description: "Another website inside of the dashboard",
        defaults: { source: "https://example.com", height: 400 },
        fields: [["source", "URL", "text"], ["height", "Height", "number"]],
    },
    "html": {
        name: "HTML",
        description: "Your own markup",
        defaults: { source: "<p>Hello</p>" },
        fields: [["source", "HTML", "code"]],
    },
    "custom-api": {
        name: "Custom API",
        description: "Any JSON API, shown through a template",
        defaults: { url: "https://", template: "<p>{{ .JSON.String \"name\" }}</p>" },
        fields: [["url", "URL", "text"], ["template", "Template", "code"], ["method", "Method", "text", { placeholder: "GET" }], map("headers", "Headers"), map("parameters", "Parameters"), ["frameless", "No frame", "bool"], insecure],
    },
    "extension": {
        name: "Extension",
        description: "Widgets made by the community",
        defaults: { url: "http://" },
        fields: [["url", "URL", "text"], map("parameters", "Parameters"), map("headers", "Headers"), ["allow-potentially-dangerous-html", "Allow HTML", "bool"]],
    },
    "group": {
        name: "Tabbed group",
        description: "Several widgets in the space of one",
        container: true,
        defaults: { widgets: [] },
        fields: [["widgets", "Widgets", "widgets"]],
    },
    "split-column": {
        name: "Side by side",
        description: "Widgets next to each other within a column",
        container: true,
        defaults: { widgets: [] },
        fields: [["max-columns", "Maximum columns", "number", { placeholder: "2" }], ["widgets", "Widgets", "widgets"]],
    },
    "calendar-legacy": { name: "Calendar (old)", description: "", hidden: true, fields: [["start-sunday", "Start on Sunday", "bool"]] },
};

export const themePresets = {
    "Default": {},
    "Teal City": { "background-color": "225 14 15", "primary-color": "157 47 65", "contrast-multiplier": 1.1 },
    "Catppuccin Frappe": { "background-color": "229 19 23", "contrast-multiplier": 1.2, "primary-color": "222 74 74", "positive-color": "96 44 68", "negative-color": "359 68 71" },
    "Catppuccin Mocha": { "background-color": "240 21 15", "contrast-multiplier": 1.2, "primary-color": "217 92 83", "positive-color": "115 54 76", "negative-color": "347 70 65" },
    "Camouflage": { "background-color": "186 21 20", "contrast-multiplier": 1.2, "primary-color": "97 13 80" },
    "Gruvbox": { "background-color": "0 0 16", "primary-color": "43 59 81", "positive-color": "61 66 44", "negative-color": "6 96 59" },
    "Kanagawa": { "background-color": "240 13 14", "primary-color": "51 33 68", "negative-color": "358 100 68", "contrast-multiplier": 1.2 },
    "Tucan": { "background-color": "50 1 6", "primary-color": "24 97 58", "negative-color": "209 88 54" },
    "Dracula": { "background-color": "231 15 21", "primary-color": "265 89 79", "contrast-multiplier": 1.2, "positive-color": "135 94 66", "negative-color": "0 100 67" },
    "Neon Pink": { "background-color": "240 27 11", "contrast-multiplier": 1.5, "primary-color": "321 100 71", "positive-color": "165 78 51", "negative-color": "360 100 71" },
    "Catppuccin Latte": { "light": true, "background-color": "220 23 95", "contrast-multiplier": 1.0, "primary-color": "220 91 54", "positive-color": "109 58 40", "negative-color": "347 87 44" },
    "Peachy": { "light": true, "background-color": "28 40 77", "primary-color": "155 100 20", "negative-color": "0 100 60", "contrast-multiplier": 1.1, "text-saturation-multiplier": 0.5 },
    "Zebra": { "light": true, "background-color": "0 0 95", "primary-color": "0 0 10", "negative-color": "0 90 50" },
};
