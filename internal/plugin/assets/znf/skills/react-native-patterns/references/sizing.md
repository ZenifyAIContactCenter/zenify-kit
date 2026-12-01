# Spacing, control sizes, touch targets

Detail for `react-native-patterns` § Spacing, control sizes, touch targets. The repo's `<repo>-conventions` skill names the actual
token values; this file is the generic reasoning.

- Spacing (padding / margin / gap) comes from a role-named scale on a 4pt grid anchored to the
  platform defaults (iPhone side margin 16, wide 20, stack gap ~8), e.g. `tight 4 · related 8 ·
  group 12 · margin 16 · section 24`. HIG publishes no spacing scale — say so in the theme file.
- Control heights come from tokens too, copied from the system controls: iOS buttons ~28 / 34 / 50
  (small / regular / large; a full-width primary button is large), single-line inputs 44 in a form,
  ~50 standalone, ~36 for a search bar; Material buttons 40dp, text fields 56dp. Point the shared
  button / input components at these tokens instead of migrating every call site.
- Touch target: at least 44×44pt (iOS) / 48×48dp (Android). A control drawn smaller keeps the visual
  size and adds `hitSlop` up to the target. For an input, make the whole box a `Pressable` that
  focuses the `TextInput` (via a ref) — `hitSlop` on a plain `View` wrapper does nothing, and a tap
  on the icon or padding otherwise misses the field.
- Typed text in an input uses the body size (iOS 17pt). Do not set `lineHeight` on a single-line
  `TextInput`: iOS offsets the text vertically.
- Card and list rows: primary text body, secondary subhead / footnote; rows of the same kind on one
  screen share one height and one gap (mixed 55 / 57pt cards with 12 / 14pt gaps read as a bug).
- Shrinking a control below the target, or changing a size app-wide, is a visible change: list the
  screens it touches and screenshot them before and after.
