package io.github.devhari1433.torrentstreamer.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp

/** Always dark, as the app is mostly a video screen. Amber marks the playhead, teal the data. */
private val colors = darkColorScheme(
    primary = Color(0xFFF5B84C),
    onPrimary = Color(0xFF2B1D00),
    primaryContainer = Color(0xFF4A3510),
    onPrimaryContainer = Color(0xFFFFDDA6),
    secondary = Color(0xFF7FD1C0),
    onSecondary = Color(0xFF00201B),
    secondaryContainer = Color(0xFF1F4A42),
    onSecondaryContainer = Color(0xFFB9F2E5),
    background = Color(0xFF101418),
    onBackground = Color(0xFFE8EBEE),
    surface = Color(0xFF101418),
    onSurface = Color(0xFFE8EBEE),
    surfaceVariant = Color(0xFF222932),
    onSurfaceVariant = Color(0xFFB5BEC8),
    surfaceContainerLowest = Color(0xFF0B0E11),
    surfaceContainerLow = Color(0xFF161B21),
    surfaceContainer = Color(0xFF1A2027),
    surfaceContainerHigh = Color(0xFF222932),
    surfaceContainerHighest = Color(0xFF2B343F),
    outline = Color(0xFF7D8894),
    outlineVariant = Color(0xFF3A444F),
    error = Color(0xFFFFB4AB),
    onError = Color(0xFF690005),
)

private val typography = Typography().run {
    copy(
        headlineMedium = headlineMedium.copy(fontWeight = FontWeight.SemiBold, letterSpacing = (-0.5).sp),
        titleLarge = titleLarge.copy(fontWeight = FontWeight.SemiBold),
        titleMedium = titleMedium.copy(fontWeight = FontWeight.SemiBold),
    )
}

/** Digits of equal width, so that changing numbers do not move. */
fun TextStyle.tabular() = copy(fontFeatureSettings = "tnum")

@Composable
fun AppTheme(content: @Composable () -> Unit) =
    MaterialTheme(colorScheme = colors, typography = typography, content = content)
