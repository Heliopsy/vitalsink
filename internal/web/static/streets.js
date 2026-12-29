// Streets under the routes, from the map file of this server. The drawing of the page stays
// until everything has loaded, and for good if the browser cannot show a map.
const script = document.querySelector("script[data-library]");
const ground = document.querySelector(".ground[data-lat]");
const drawing = ground.querySelector("svg");

const at = Object.fromEntries(["lat", "lon", "east", "north"].map((n) => [n, Number(ground.dataset[n])]));
const places = (line) => line.slice(1).split("L").map((p) => {
  const [x, y] = p.split(" ").map(Number);
  return [at.lon + x * at.east, at.lat - y * at.north];
});
const routes = [...drawing.querySelectorAll("path[data-line]")].map((path, id) => ({
  type: "Feature",
  geometry: { type: "MultiLineString", coordinates: path.dataset.line.split("M").slice(1).map((l) => places(`M${l}`)) },
  properties: { id, colour: path.classList[1], month: Number(path.parentElement.dataset.month ?? 0) },
  link: path.closest("a"),
}));
const every = routes.flatMap((r) => r.geometry.coordinates.flat());

// The browser works out the colours of the style sheet, and writes them in a form that is easy to read.
const probe = document.createElement("i");
const colour = (value) => {
  probe.style.color = `color-mix(in srgb, ${value}, ${value})`;
  const [r, g, b] = getComputedStyle(probe).color.match(/[\d.e-]+/g).slice(-3).map((n) => Math.round(Number(n) * 255));
  return `rgb(${r},${g},${b})`;
};
const routeColours = () => [...new Set(routes.map((r) => r.properties.colour))].flatMap((name) => [name, colour(getComputedStyle(drawing.querySelector(`.${name}[data-line]`)).stroke)]);

const zoomed = (...steps) => ["interpolate", ["exponential", 1.5], ["zoom"], ...steps];
const is = (key, ...values) => ["match", ["get", key], values, true, false];

const style = () => {
  ground.append(probe);
  const [land, green, water, road, edge, path, house, label, card, text] =
    ["map-land", "map-green", "map-water", "map-road", "map-edge", "map-path", "map-house", "soft", "card", "text"].map((n) => colour(`var(--${n})`));
  const lines = routeColours();
  const [start, finish] = ["start", "finish"].map((n) => drawing.querySelector(`.end.${n}`)).map((e) => e && colour(getComputedStyle(e).fill));
  probe.remove();

  const layer = (id, type, source, filter, paint, more = {}) => ({ id, type, source: "streets", "source-layer": source, ...(filter && { filter }), paint, ...more });
  const round = { "line-cap": "round", "line-join": "round" };
  const name = ["coalesce", ["get", "name:en"], ["get", "name"]];
  const letters = { "text-color": label, "text-halo-color": land, "text-halo-width": 1.5 };
  // Wide roads first, so that crossings look closed.
  const roads = [["minor_road", 12, 0.3, 7], ["major_road", 7, 0.5, 11], ["highway", 4, 0.8, 14]];
  const width = (from, thin, wide, extra) => zoomed(from, thin + extra, 18, wide + extra);
  const own = (id, paint, extra = {}) => ({ id, type: "line", source: "routes", layout: round, paint, ...extra });
  const ends = [[every[0], start, 10], [every.at(-1), finish, 5]].filter(([, c]) => c);

  return {
    version: 8,
    sources: {
      // An address with a host, because the worker needs one.
      streets: { type: "vector", url: `pmtiles://${new URL(script.dataset.map, location.href)}` },
      routes: { type: "geojson", tolerance: 0.2, data: { type: "FeatureCollection", features: routes.map(({ link, ...r }) => r) } },
      ends: { type: "geojson", data: { type: "FeatureCollection", features: ends.map(([p, c, r]) => ({ type: "Feature", geometry: { type: "Point", coordinates: p }, properties: { c, r } })) } },
    },
    layers: [
      { id: "land", type: "background", paint: { "background-color": land } },
      layer("cover", "fill", "landcover", is("kind", "forest", "grassland", "scrub"), { "fill-color": green, "fill-opacity": ["interpolate", ["linear"], ["zoom"], 5, 0.6, 7, 0] }),
      layer("green", "fill", "landuse", is("kind", "park", "forest", "wood", "nature_reserve", "national_park", "garden", "grass", "meadow", "scrub", "cemetery", "golf_course", "recreation_ground", "village_green", "zoo"), { "fill-color": green }),
      layer("water", "fill", "water", ["==", ["geometry-type"], "Polygon"], { "fill-color": water }),
      layer("rivers", "line", "water", ["==", ["geometry-type"], "LineString"], { "line-color": water, "line-width": zoomed(8, 0.5, 18, 6) }, { layout: round }),
      layer("houses", "fill", "buildings", null, { "fill-color": house, "fill-opacity": ["interpolate", ["linear"], ["zoom"], 13, 0, 14.5, 1] }, { minzoom: 13 }),
      layer("borders", "line", "boundaries", is("kind", "country"), { "line-color": label, "line-width": 1, "line-opacity": 0.5, "line-dasharray": [3, 2] }),
      layer("rails", "line", "roads", is("kind", "rail"), { "line-color": edge, "line-width": zoomed(9, 0.5, 18, 2.5) }, { minzoom: 9 }),
      layer("paths", "line", "roads", is("kind", "path"), { "line-color": path, "line-width": zoomed(13, 0.7, 18, 2.5), "line-dasharray": [2, 1.5] }, { minzoom: 13 }),
      ...roads.map(([kind, from, thin, wide]) => layer(`${kind}-edge`, "line", "roads", is("kind", kind), { "line-color": edge, "line-width": width(from, thin, wide, 1.5) }, { minzoom: from, layout: round })),
      ...roads.map(([kind, from, thin, wide]) => layer(kind, "line", "roads", is("kind", kind), { "line-color": road, "line-width": width(from, thin, wide, 0) }, { minzoom: from, layout: round })),
      layer("street-names", "symbol", "roads", is("kind", "highway", "major_road", "minor_road", "path"), letters,
        { minzoom: 14, layout: { "symbol-placement": "line", "text-field": name, "text-font": ["Inter"], "text-size": 11 } }),
      own("route-edge", { "line-color": card, "line-width": zoomed(8, 3, 16, 8), "line-opacity": 0.7 }),
      own("route", { "line-color": ["match", ["get", "colour"], ...lines, text], "line-width": zoomed(8, 2, 16, 4.5) }),
      own("route-chosen", { "line-color": text, "line-width": zoomed(8, 4, 16, 6) }, { filter: ["boolean", false] }),
      { id: "ends", type: "circle", source: "ends", paint: { "circle-color": ["get", "c"], "circle-radius": ["get", "r"], "circle-stroke-color": card, "circle-stroke-width": 2.5 } },
      layer("places", "symbol", "places", is("kind", "locality"), { ...letters, "text-color": text }, {
        layout: { "text-field": name, "text-font": ["Inter"], "text-size": ["match", ["get", "kind_detail"], "city", 14, "town", 12.5, 11], "symbol-sort-key": ["-", ["coalesce", ["get", "population_rank"], 0]] },
      }),
    ],
  };
};

const show = async () => {
  const library = await import(script.dataset.library);
  library.setWorkerUrl(script.dataset.worker);
  // Names are drawn with the typeface of the page, which holds Latin and Cyrillic letters.
  await document.fonts.load("400 16px Inter", "a\u0430");
  library.addProtocol("pmtiles", new pmtiles.Protocol().tile);

  const box = document.createElement("div");
  box.className = "streets";
  ground.append(box);
  const all = every.reduce((b, p) => b.extend(p), new library.LngLatBounds(every[0], every[0]));
  const padding = Math.min(50, ground.clientWidth / 10);
  let map;
  try {
    map = new library.Map({
      container: box, style: style(), bounds: all, fitBoundsOptions: { padding, maxZoom: 16 }, maxZoom: 18,
      attributionControl: false, cooperativeGestures: true, dragRotate: false, touchPitch: false, maxPitch: 0,
    });
  } catch (error) {
    box.remove();
    throw error;
  }
  map.touchZoomRotate.disableRotation();
  map.keyboard.disableRotation();
  map.addControl(new library.ScaleControl({ unit: ground.dataset.unit }), "bottom-left");
  map.getCanvas().setAttribute("aria-label", drawing.getAttribute("aria-label"));

  let month = Infinity;
  let last = Infinity;
  let near = -1;
  const filter = () => {
    const shown = ["<=", ["get", "month"], month];
    for (const id of ["route-edge", "route"]) map.setFilter(id, month === Infinity ? null : shown);
    map.setFilter("route-chosen", ["any", ["==", ["get", "id"], near], ["all", ["==", ["get", "month"], month], month < last]]);
  };

  map.once("load", () => {
    ground.querySelectorAll(".zoom, .scale").forEach((e) => e.remove());
    const buttons = document.createElement("div");
    buttons.className = "zoom";
    for (const [name, sign, act] of [["Zoom in", "+", () => map.zoomIn()], ["Zoom out", "\u2212", () => map.zoomOut()],
      ["Show all", "\u2922", () => map.fitBounds(all, { padding, maxZoom: 16 })]]) {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = sign;
      b.setAttribute("aria-label", name);
      b.addEventListener("click", act);
      buttons.append(b);
    }
    const credit = document.createElement("a");
    credit.className = "credit";
    credit.href = "https://www.openstreetmap.org/copyright";
    credit.rel = "noreferrer";
    credit.textContent = "\u00a9 OpenStreetMap contributors";
    ground.append(buttons, credit);
    ground.classList.add("with-streets");

    const range = document.querySelector(".timeline input");
    if (range) {
      last = Number(range.max);
      const follow = () => { month = Number(range.value); filter(); };
      drawing.addEventListener("month", follow);
      follow();
    }
  });

  // The newest route within reach of the pointer.
  const under = ({ x, y }) => {
    const found = map.getLayer("route") && map.queryRenderedFeatures([[x - 7, y - 7], [x + 7, y + 7]], { layers: ["route"] });
    return routes[Math.max(-1, ...(found || []).map((f) => f.properties.id))];
  };
  if (routes.some((r) => r.link)) {
    map.on("mousemove", (e) => {
      const route = under(e.point);
      const now = route ? route.properties.id : -1;
      if (now === near) return;
      near = now;
      map.getCanvas().style.cursor = route ? "pointer" : "";
      map.getCanvas().title = route ? route.link.querySelector("title").textContent : "";
      filter();
    });
    map.on("click", (e) => {
      const route = under(e.point);
      if (!route) return;
      if (e.originalEvent.ctrlKey || e.originalEvent.metaKey) open(route.link.getAttribute("href"));
      else location.assign(route.link.getAttribute("href"));
    });
  }
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
    map.setStyle(style(), { diff: false });
    map.once("style.load", filter);
  });
};
if (every.length) show().catch((error) => console.warn("no streets", error));
