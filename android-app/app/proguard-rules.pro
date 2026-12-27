# Native code finds these classes and methods by name.
-keep class go.** { *; }
-keep class torrentengine.** { *; }

# Annotations that OkHttp and Media3 refer to but do not ship.
-dontwarn org.jspecify.**
