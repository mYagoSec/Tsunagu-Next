package android.net

import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class UriTest {
    @Test
    fun `reads the parts of a url`() {
        val uri = Uri.parse("https://user@cdn.example.com:8443/a%20b/c.m3u8?t=1+2&x=%2F&t=3#frag")
        assertEquals("https", uri.scheme)
        assertEquals("cdn.example.com", uri.host)
        assertEquals(8443, uri.port)
        assertEquals("/a b/c.m3u8", uri.path)
        assertEquals(listOf("a b", "c.m3u8"), uri.pathSegments)
        assertEquals("c.m3u8", uri.lastPathSegment)
        assertEquals("1 2", uri.getQueryParameter("t"))
        assertEquals(listOf("1 2", "3"), uri.getQueryParameters("t"))
        assertEquals("/", uri.getQueryParameter("x"))
        assertNull(uri.getQueryParameter("missing"))
        assertEquals("frag", uri.fragment)
    }

    @Test
    fun `encodes and decodes like Android`() {
        assertEquals("a%20b%2Fc%3F%C3%A9_-!.~'()*", Uri.encode("a b/c?é_-!.~'()*"))
        assertEquals("a/b", Uri.encode("a/b", "/"))
        assertEquals("a+b é", Uri.decode("a+b %C3%A9"))
        assertEquals("100�", Uri.decode("100%"))
    }

    @Test
    fun `builds on an existing url`() {
        val built = Uri.parse("https://example.com/api").buildUpon()
            .appendPath("search")
            .appendQueryParameter("q", "one piece")
            .toString()
        assertEquals("https://example.com/api/search?q=one%20piece", built)
        val file = File("/tmp/a b")
        val fileUri = Uri.fromFile(file)
        assertEquals("file", fileUri.scheme)
        val expectedPathSuffix = file.absolutePath.replace(File.separatorChar, '/')
        assertTrue(fileUri.path.endsWith(expectedPathSuffix), "file URI path ${fileUri.path} should end with $expectedPathSuffix")
        assertTrue(fileUri.toString().endsWith("a%20b"), "file URI should encode spaces: $fileUri")
    }
}
