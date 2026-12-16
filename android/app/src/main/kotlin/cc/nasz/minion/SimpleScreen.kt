package cc.nasz.minion

import android.app.Activity
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.StateListDrawable
import android.os.Build
import android.view.Gravity
import android.view.View
import android.view.WindowInsets
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

/** The look of the main screen for the small guided screens (Set up this device, Make this device hands-off). */
open class SimpleScreen : Activity() {
    protected val mint = Color.parseColor("#83E2BA")
    protected val ink = Color.parseColor("#CFD8DA")
    protected val warn = Color.parseColor("#F3C969")

    /** A scrolling page of at most 760 dp, as the main screen; [build] adds the rows to the page. */
    protected fun page(build: (LinearLayout) -> Unit): View {
        val scroll = ScrollView(this).apply { isFillViewport = true }
        scroll.setPadding(dp(22), dp(28), dp(22), dp(28))
        scroll.clipToPadding = false
        if (Build.VERSION.SDK_INT >= 30) {
            scroll.setOnApplyWindowInsetsListener { view, insets ->
                val bars = insets.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout())
                view.setPadding(dp(22) + bars.left, dp(28) + bars.top, dp(22) + bars.right, dp(28) + bars.bottom)
                insets
            }
        } else {
            scroll.fitsSystemWindows = true
        }
        val page = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        val available = resources.configuration.screenWidthDp - 44
        val width = if (available > 760) dp(760) else FrameLayout.LayoutParams.MATCH_PARENT
        scroll.addView(page, FrameLayout.LayoutParams(width, FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        build(page)
        return scroll
    }

    protected fun label(text: String, size: Float, color: Int, bold: Boolean = false) = TextView(this).apply {
        this.text = text
        textSize = size
        setTextColor(color)
        setLineSpacing(dp(2).toFloat(), 1f)
        if (bold) setTypeface(typeface, Typeface.BOLD)
    }

    protected fun button(text: String, action: () -> Unit) = Button(this).apply {
        id = View.generateViewId()
        this.text = text
        isAllCaps = false
        minHeight = dp(48)
        textSize = 16f
        gravity = Gravity.CENTER_VERTICAL or Gravity.START
        setPadding(dp(16), dp(8), dp(16), dp(8))
        setTextColor(Color.WHITE)
        background = StateListDrawable().apply {
            addState(intArrayOf(android.R.attr.state_focused), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(android.R.attr.state_pressed), surface("#295446", "#83E2BA", 2))
            addState(intArrayOf(), surface("#252F35", "#3B4B51"))
        }
        setOnClickListener { action() }
    }

    protected fun surface(fill: String, stroke: String, line: Int = 1) = GradientDrawable().apply {
        setColor(Color.parseColor(fill))
        setStroke(dp(line), Color.parseColor(stroke))
        cornerRadius = dp(9).toFloat()
    }

    protected fun dp(value: Int) = (value * resources.displayMetrics.density + 0.5f).toInt()

    protected fun row(top: Int) = LinearLayout.LayoutParams(
        LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT,
    ).apply { topMargin = dp(top) }

    protected fun View.visible(show: Boolean) { visibility = if (show) View.VISIBLE else View.GONE }

    protected fun TextView.show(value: String) {
        text = value
        visible(value.isNotEmpty())
    }

    /** Starts the first of [intents] Android has; false when none. */
    protected fun openFirst(vararg intents: android.content.Intent): Boolean {
        for (intent in intents) {
            try {
                startActivity(intent)
                return true
            } catch (_: android.content.ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        return false
    }

    override fun onResume() {
        super.onResume()
        AppForeground.resumed = this
    }

    override fun onPause() {
        if (AppForeground.resumed === this) AppForeground.resumed = null
        super.onPause()
    }
}

/** The resumed screen of this app, if any: a Hub request may open a screen from it (no background start). */
internal object AppForeground {
    @Volatile var resumed: Activity? = null
}
