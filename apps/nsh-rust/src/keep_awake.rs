//! Keeps the screen on while the player window is open.
//!
//! NSH 0.7.2's Android backend plays into a `TextureView` and never calls
//! `setKeepScreenOn`, so the system sleeps the screen mid-playback. A view of
//! our own takes care of it: `View.setKeepScreenOn(true)` holds the window
//! awake while the view is attached and lets go when the element is removed.

use nsh_core::prelude::*;

#[cfg(target_os = "android")]
pub fn factory() -> nsh::ComponentFactory {
    use std::rc::Rc;

    use nsh::jni::{
        JNIEnv,
        objects::{GlobalRef, JValue},
    };
    use nsh_core::JsonValue;

    struct KeepAwake {
        view: GlobalRef,
    }

    impl nsh::NativeComponent for KeepAwake {
        fn view(&self) -> &GlobalRef {
            &self.view
        }

        fn set_prop(&mut self, _env: &mut JNIEnv<'_>, _name: &str, _value: Option<&JsonValue>) {}
    }

    Rc::new(|cx: nsh::ComponentContext| {
        let view = cx.with_env(|env| {
            let view = env.new_object(
                "android/view/View",
                "(Landroid/content/Context;)V",
                &[JValue::Object(cx.android_context().as_obj())],
            )?;
            env.call_method(&view, "setKeepScreenOn", "(Z)V", &[JValue::Bool(1)])?;
            env.new_global_ref(view)
        });
        Box::new(KeepAwake {
            view: view.expect("a view holds the player's screen on"),
        }) as Box<dyn nsh::NativeComponent>
    })
}

/// The element the player mounts: nothing to see, it only holds the window
/// awake while it is in the tree.
#[cfg(target_os = "android")]
pub fn element() -> impl IntoElement {
    nsh_core::element::native("keep-awake").w(px(1.0)).h(px(1.0)).absolute()
}

#[cfg(not(target_os = "android"))]
pub fn element() -> impl IntoElement {
    view().w(px(0.0)).h(px(0.0))
}
