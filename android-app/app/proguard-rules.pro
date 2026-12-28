# Native code finds these classes and methods by name.
-keep class go.** { *; }
-keep class torrentengine.** { *; }

# Annotations that Media3 refers to but does not ship.
-dontwarn org.jspecify.**
