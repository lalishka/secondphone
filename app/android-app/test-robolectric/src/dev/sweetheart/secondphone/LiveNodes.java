package dev.sweetheart.secondphone;

import android.view.accessibility.AccessibilityNodeInfo;

import org.robolectric.annotation.Implementation;
import org.robolectric.annotation.Implements;
import org.robolectric.annotation.RealObject;
import org.robolectric.shadows.ShadowAccessibilityNodeInfo;

import java.util.function.Predicate;

/** Robolectric's refresh() brings nothing new; on a phone it reads the node again. now does that here. */
@Implements(AccessibilityNodeInfo.class)
public class LiveNodes extends ShadowAccessibilityNodeInfo {
    /** Puts what a node is by now into it and says whether it is still there. */
    static Predicate<AccessibilityNodeInfo> now;

    @RealObject private AccessibilityNodeInfo node;

    @Implementation
    protected boolean refresh() {
        return now == null || now.test(node);
    }
}
