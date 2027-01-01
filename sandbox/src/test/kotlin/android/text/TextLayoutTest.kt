package android.text

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Typeface
import android.text.style.StyleSpan
import android.text.style.URLSpan
import android.text.util.Linkify
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

class TextLayoutTest {
    @Test
    fun `html becomes text with paragraph breaks and spans`() {
        val text = Html.fromHtml("<p>One <b>bold</b>\n  word</p><p>Two<br>lines</p>", Html.FROM_HTML_MODE_LEGACY)
        assertEquals("One bold word\n\nTwo\nlines\n\n", text.toString())
        val bold = text.getSpans(0, text.length, StyleSpan::class.java).single()
        assertEquals("bold", text.subSequence(text.getSpanStart(bold), text.getSpanEnd(bold)).toString())
        assertEquals(Typeface.BOLD, bold.style)
    }

    // The way keiyoushi's text interceptor draws a chapter's text as a page.
    @Test
    fun `long text wraps and draws within the layout's height`() {
        val paint = TextPaint().apply {
            color = 0xFF000000.toInt()
            textSize = 30f
            setTypeface(Typeface.DEFAULT)
            isAntiAlias = true
        }
        val story = "The quick brown fox jumps over the lazy dog. ".repeat(20)
        @Suppress("DEPRECATION")
        val layout = StaticLayout(SpannableString(story), paint, 900, Layout.Alignment.ALIGN_NORMAL, 1.1f, 2f, true)
        assertTrue(layout.getLineCount() > 5, "wrapped into ${layout.getLineCount()} lines")
        val bitmap = Bitmap.createBitmap(1000, layout.getHeight() + 50, Bitmap.Config.ARGB_8888)
        Canvas(bitmap).apply {
            drawColor(0xFFFFFFFF.toInt())
            save()
            translate(50f, 25f)
            layout.draw(this)
            restore()
        }
        val inkedRows = mutableSetOf<Int>()
        var minInkX = bitmap.width
        var maxInkX = -1
        for (y in 0 until bitmap.height) {
            for (x in 0 until bitmap.width) {
                if (bitmap.getPixel(x, y) and 0xFF < 0x80) {
                    inkedRows += y
                    minInkX = minOf(minInkX, x)
                    maxInkX = maxOf(maxInkX, x)
                }
            }
        }
        assertTrue(inkedRows.size > layout.getLineCount() * 10, "${inkedRows.size} rows have ink")
        // AWT's anti-aliased glyph bounds can spill one raster pixel beyond the advance box.
        // Keep the test focused on real clipping instead of rejecting that font-rendering edge.
        assertTrue(minInkX >= 49, "ink extends more than one raster pixel beyond the left edge at x=$minInkX")
        assertTrue(maxInkX < 50 + layout.getWidth() + 1, "visible ink reaches x=$maxInkX beyond the layout width ${layout.getWidth()}")
        val lastInkedRow = inkedRows.maxOrNull() ?: -1
        assertTrue(lastInkedRow < layout.getHeight() + 25, "ink below the layout at row $lastInkedRow")
    }

    @Test
    fun `a slice keeps the spans inside it, clipped`() {
        val text = SpannableString("plain bold tail")
        text.setSpan(StyleSpan(Typeface.BOLD), 6, 10, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        val slice = text.subSequence(8, 15) as Spanned
        val bold = slice.getSpans(0, slice.length, StyleSpan::class.java).single()
        assertEquals(0 to 2, slice.getSpanStart(bold) to slice.getSpanEnd(bold))
    }

    @Test
    fun `of overlapping links the longer stays`() {
        val text = SpannableString("http://me@example.org")
        assertTrue(Linkify.addLinks(text, Linkify.ALL))
        assertEquals(listOf("http://me@example.org"), text.getSpans(0, text.length, URLSpan::class.java).map { it.getURL() })
    }

    @Test
    fun `linkify marks web urls and emails`() {
        val text = SpannableString("Site: https://example.org/a. Mail me@example.org")
        assertTrue(Linkify.addLinks(text, Linkify.ALL))
        val urls = text.getSpans(0, text.length, URLSpan::class.java).map { it.getURL() }
        assertEquals(listOf("https://example.org/a", "mailto:me@example.org"), urls)
    }
}
