/**
 * Which functions have been on the list, and since when.
 *
 * The report alone is a snapshot, and a snapshot cannot tell a function that
 * has been the worst in the repository for five months from one that arrived
 * last week. It also cannot be deduplicated: anything built on top of this
 * that files work items would file the same one for `UpdateChat` every
 * month, forever.
 *
 * So the series carries a watchlist keyed by function identity. Entries are
 * upserted, never re-created, and a `firstSeen` that does not move is what a
 * ticket layer can dedupe against.
 */

/**
 * The identity as a deterministic slug, for anything that would rather
 * search its own tracker for an existing item than diff this file:
 * `datastore.(*Datastore).UpdateChat` → `complexity-datastore-datastore-updatechat`.
 * Repetitive, because the package name and the receiver type usually agree;
 * left exact rather than prettied up, since collapsing repeated segments is
 * how two different functions end up sharing one key.
 *
 * Same key, different serialisation — so a ticket layer can dedupe by
 * searching for the slug, or by reading `firstSeen`, and neither approach
 * needs the tool to change.
 */
export function slug(id) {
  return `complexity-${id.replace(/[^A-Za-z0-9]+/g, '-').replace(/^-+|-+$/g, '').toLowerCase()}`;
}

/**
 * Fold this month's rankings into the watchlist.
 *
 * Returns the merged list plus what changed, which is the interesting part:
 * `arrived` is new work, `left` is work that got done (or code that was
 * deleted, which the report is careful not to claim as the same thing).
 */
export function mergeWatchlist(previous = {}, ranked = [], date) {
  const merged = {};
  const arrived = [];
  const present = new Set();

  for (const row of ranked) {
    // A function can arrive here twice in one pass, because it is listed in
    // both rankings. Checking `previous` alone would report it as two
    // arrivals and hand a ticket layer two items for one function — the
    // duplicate this whole file exists to prevent.
    if (present.has(row.id)) continue;
    present.add(row.id);
    const before = previous[row.id];
    merged[row.id] = {
      pkg: row.pkg,
      func: row.func,
      pos: row.pos,
      cognitive: row.cognitive,
      cyclomatic: row.cyclomatic,
      ratio: row.ratio,
      // An entry that was here last month keeps the date it arrived. This is
      // the whole dedupe key: it must survive a rename of the file, a move
      // of the function within it, and a change in either score.
      firstSeen: before?.firstSeen ?? date,
      lastSeen: date,
    };
    if (!before) arrived.push(merged[row.id]);
  }

  // Entries that dropped off are kept with their old lastSeen rather than
  // deleted, so "when did this stop being a problem" stays answerable and a
  // function that comes back is recognised as a return, not a new arrival.
  const left = [];
  for (const [id, entry] of Object.entries(previous)) {
    if (present.has(id)) continue;
    merged[id] = entry;
    if (entry.lastSeen !== date) left.push({ id, ...entry });
  }

  return { watchlist: merged, arrived, left };
}

/** Entries currently on the list, worst cognitive score first. */
export function currentEntries(watchlist = {}, date) {
  return Object.entries(watchlist)
    .filter(([, e]) => e.lastSeen === date)
    .map(([id, e]) => ({ id, ...e }))
    .sort((a, b) => (b.cognitive ?? 0) - (a.cognitive ?? 0));
}

/**
 * Months a function has been listed, counting inclusively, for the report's
 * "since" column. Whole months, because the series is monthly and a day
 * count invites a precision the measurement does not have.
 */
export function monthsListed(firstSeen, asOf) {
  const [fy, fm] = firstSeen.split('-').map(Number);
  const [ay, am] = asOf.split('-').map(Number);
  return (ay - fy) * 12 + (am - fm);
}
