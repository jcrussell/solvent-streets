# Examples

Each directory holds a ready-to-run `pvmt.toml`, and each config's header
comment says what it covers. Run one as in the
[quickstart](../README.md#quickstart), from its directory.

**Start with [livermore-ca](livermore-ca/).** It is the smallest config that
exercises the whole pipeline: one city, from OpenStreetMap.

There are two kinds:

- **Metro configs** cover one metro area, so the dashboard's Compare tab
  ranks neighboring cities against each other.
- **National rollups** pick cities by a category instead of by place:
  [top-50-cities](top-50-cities/), [large-cities-us](large-cities-us/),
  [state-capitals-us](state-capitals-us/),
  [college-towns-us](college-towns-us/) and
  [springfields-us](springfields-us/).

**[all](all/)** is the config behind the showcase. It declares no cities of
its own: it `[[include]]`s the other examples and reads the data they have
already ingested and computed. Livermore arrives through `bay-area-ca`, so
`livermore-ca`'s own data is not read
([how](../docs/configuration.md#config-identity-config_id)). A city in two
examples appears under both of its groups, at the cost of a second ingest.

Two conventions:

- Every city is named `"City, ST"`. The state suffix gives each its own slug,
  which is what keeps the 21 Springfields apart.
- No example sets `allow_private_arcgis`. It turns off the
  [address guard](../SECURITY.md#address-guard), and a shipped config that
  set it would read as a recommendation.
