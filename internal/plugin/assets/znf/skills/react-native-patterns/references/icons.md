# Icons

Read when adding or replacing an icon in a React Native app.

- When the app depends on `lucide-react-native`, a **new** icon comes from it. If the screen mirrors a
  web screen that uses `lucide-react`, use the **same icon name** so both apps show the same glyph.
- Color, size and stroke go through props (`color`, `size`, `strokeWidth`): color from a theme token,
  never a hex literal; size and stroke from a named constant, not a bare number in JSX:

  ```tsx
  import { MessageSquare } from 'lucide-react-native';

  const ICON_SIZE = 16; // module constant, next to the other size constants

  <MessageSquare size={ICON_SIZE} color={colors.text.primary} />
  ```

- Do not swap existing icons from another set (vector-icon fonts, a UI kit's icon component) across
  the app inside a feature PR: a different glyph is a visible design change and needs before/after
  screenshots. Replacing the icons of the screen you are already changing is fine.
- `lucide-react-native` renders through `react-native-svg`, which has native code: adding either to
  an app that lacks it is a native change (rebuild both platforms, no OTA).
