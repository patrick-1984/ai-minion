// A small strict JSON reader and writer shared by the Minion app and the controller (android/shared): the
// controller's signed statements and the Hub's authorizations are checked in plain JVM unit tests, where
// Android's org.json is not available. Pure Kotlin.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.shared

/** A JSON value: Map<String, Any?>, List<Any?>, String, Long, Double, Boolean or null. */
object MiniJson {
    class Malformed(msg: String) : IllegalArgumentException(msg)

    /** Parses one JSON document; trailing content, duplicate keys and nesting beyond 32 levels are malformed. */
    fun parse(text: String): Any? {
        val p = Parser(text)
        val v = p.value(0)
        p.skipSpace()
        if (p.i != text.length) throw Malformed("trailing content")
        return v
    }

    fun obj(text: String): Map<String, Any?> = parse(text) as? Map<String, Any?> ?: throw Malformed("not an object")

    /** Writes [v] compactly: maps keep their insertion order. */
    fun write(v: Any?): String = StringBuilder().also { put(it, v) }.toString()

    private fun put(b: StringBuilder, v: Any?) {
        when (v) {
            null -> b.append("null")
            is String -> quote(b, v)
            is Boolean -> b.append(v)
            is Int, is Long -> b.append(v.toString())
            is Double -> { require(v.isFinite()); b.append(if (v == Math.floor(v) && Math.abs(v) < 1e15) v.toLong().toString() else v.toString()) }
            is Map<*, *> -> {
                b.append('{')
                var first = true
                for ((k, x) in v) {
                    if (!first) b.append(',')
                    first = false
                    quote(b, k as String)
                    b.append(':')
                    put(b, x)
                }
                b.append('}')
            }
            is List<*> -> {
                b.append('[')
                v.forEachIndexed { i, x -> if (i > 0) b.append(','); put(b, x) }
                b.append(']')
            }
            else -> throw IllegalArgumentException("not a JSON value: ${v.javaClass.simpleName}")
        }
    }

    private fun quote(b: StringBuilder, s: String) {
        b.append('"')
        for (c in s) {
            when {
                c == '"' -> b.append("\\\"")
                c == '\\' -> b.append("\\\\")
                c == '\n' -> b.append("\\n")
                c == '\r' -> b.append("\\r")
                c == '\t' -> b.append("\\t")
                c < ' ' || c == ' ' || c == ' ' || c == '<' || c == '>' || c == '&' -> b.append("\\u%04x".format(c.code))
                else -> b.append(c)
            }
        }
        b.append('"')
    }

    private class Parser(val s: String) {
        var i = 0

        fun skipSpace() {
            while (i < s.length && (s[i] == ' ' || s[i] == '\n' || s[i] == '\r' || s[i] == '\t')) i++
        }

        fun value(depth: Int): Any? {
            if (depth > 32) throw Malformed("too deep")
            skipSpace()
            if (i >= s.length) throw Malformed("unexpected end")
            return when (val c = s[i]) {
                '{' -> obj(depth)
                '[' -> arr(depth)
                '"' -> str()
                't' -> lit("true", true)
                'f' -> lit("false", false)
                'n' -> lit("null", null)
                else -> if (c == '-' || c in '0'..'9') num() else throw Malformed("unexpected '$c'")
            }
        }

        private fun lit(word: String, v: Any?): Any? {
            if (!s.startsWith(word, i)) throw Malformed("bad literal")
            i += word.length
            return v
        }

        private fun obj(depth: Int): Map<String, Any?> {
            i++
            val m = LinkedHashMap<String, Any?>()
            skipSpace()
            if (i < s.length && s[i] == '}') { i++; return m }
            while (true) {
                skipSpace()
                if (i >= s.length || s[i] != '"') throw Malformed("expected a key")
                val k = str()
                if (m.containsKey(k)) throw Malformed("duplicate key $k")
                skipSpace()
                if (i >= s.length || s[i] != ':') throw Malformed("expected ':'")
                i++
                m[k] = value(depth + 1)
                skipSpace()
                if (i >= s.length) throw Malformed("unexpected end")
                when (s[i++]) {
                    ',' -> continue
                    '}' -> return m
                    else -> throw Malformed("expected ',' or '}'")
                }
            }
        }

        private fun arr(depth: Int): List<Any?> {
            i++
            val l = ArrayList<Any?>()
            skipSpace()
            if (i < s.length && s[i] == ']') { i++; return l }
            while (true) {
                l.add(value(depth + 1))
                skipSpace()
                if (i >= s.length) throw Malformed("unexpected end")
                when (s[i++]) {
                    ',' -> continue
                    ']' -> return l
                    else -> throw Malformed("expected ',' or ']'")
                }
            }
        }

        private fun str(): String {
            i++
            val b = StringBuilder()
            while (true) {
                if (i >= s.length) throw Malformed("unterminated string")
                val c = s[i++]
                when {
                    c == '"' -> return b.toString()
                    c == '\\' -> {
                        if (i >= s.length) throw Malformed("bad escape")
                        when (val e = s[i++]) {
                            '"' -> b.append('"'); '\\' -> b.append('\\'); '/' -> b.append('/')
                            'b' -> b.append('\b'); 'f' -> b.append('\u000c'); 'n' -> b.append('\n')
                            'r' -> b.append('\r'); 't' -> b.append('\t')
                            'u' -> {
                                if (i + 4 > s.length) throw Malformed("bad escape")
                                b.append(s.substring(i, i + 4).toIntOrNull(16)?.toChar() ?: throw Malformed("bad escape"))
                                i += 4
                            }
                            else -> throw Malformed("bad escape \\$e")
                        }
                    }
                    c < ' ' -> throw Malformed("control character in a string")
                    else -> b.append(c)
                }
            }
        }

        private fun num(): Any {
            val start = i
            if (s[i] == '-') i++
            while (i < s.length && (s[i].isDigit() || s[i] in ".eE+-")) i++
            val t = s.substring(start, i)
            return t.toLongOrNull() ?: t.toDoubleOrNull()?.takeIf { it.isFinite() } ?: throw Malformed("bad number")
        }
    }
}

/** Typed reads of a parsed object; a missing or mistyped member reads as absent. */
fun Map<String, Any?>.str(k: String): String = this[k] as? String ?: ""
fun Map<String, Any?>.long(k: String): Long = when (val v = this[k]) { is Long -> v; is Double -> v.toLong(); else -> 0L }
fun Map<String, Any?>.bool(k: String): Boolean = this[k] as? Boolean ?: false
fun Map<String, Any?>.strings(k: String): List<String> = (this[k] as? List<*>)?.mapNotNull { it as? String } ?: emptyList()
@Suppress("UNCHECKED_CAST")
fun Map<String, Any?>.obj(k: String): Map<String, Any?>? = this[k] as? Map<String, Any?>
