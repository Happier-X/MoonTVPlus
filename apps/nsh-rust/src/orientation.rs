//! Asks the window to turn, so the player can go landscape full screen.
//!
//! A phone in a rotation lock never turns, whatever the layout does, and the
//! player needs the whole width only while the user asks for it. The activity
//! owns the orientation (`setRequestedOrientation`), so this element walks up
//! from its own view to the activity and asks there.

use nsh_core::prelude::*;

#[cfg(target_os = "android")]
pub fn factory() -> nsh::ComponentFactory {
    use std::rc::Rc;

    use nsh::jni::{
        JNIEnv,
        objects::{GlobalRef, JObject, JValue},
    };
    use nsh_core::JsonValue;

    struct Facing {
        view: GlobalRef,
    }

    impl nsh::NativeComponent for Facing {
        fn view(&self) -> &GlobalRef {
            &self.view
        }

        fn set_prop(&mut self, env: &mut JNIEnv<'_>, name: &str, value: Option<&JsonValue>) {
            if name != "mode" {
                return;
            }
            let mode = value.and_then(|value| value.as_str()).unwrap_or("auto");
            // `ActivityInfo` constants: here the app decides, not the sensor.
            let requested = match mode {
                "landscape" => 0,  // SCREEN_ORIENTATION_LANDSCAPE
                "portrait" => 1,   // SCREEN_ORIENTATION_PORTRAIT
                _ => -1,           // SCREEN_ORIENTATION_UNSPECIFIED
            };
            let _ = request(env, &self.view, requested);
        }
    }

    /// The orientation lives on the activity, not on the view.
    fn request(
        env: &mut JNIEnv<'_>,
        view: &GlobalRef,
        requested: i32,
    ) -> nsh::jni::errors::Result<()> {
        let mut context: JObject = env
            .call_method(
                view.as_obj(),
                "getContext",
                "()Landroid/content/Context;",
                &[],
            )?
            .l()?;
        for _ in 0..8 {
            if env.is_instance_of(&context, "android/app/Activity")? {
                let resources = env.call_method(
                    &context, "getResources", "()Landroid/content/res/Resources;", &[],
                )?.l()?;
                let config = env.call_method(
                    &resources, "getConfiguration", "()Landroid/content/res/Configuration;", &[],
                )?.l()?;
                let smallest_width = env.get_field(&config, "smallestScreenWidthDp", "I")?.i()?;
                // 平板跟随系统方向，避免方向锁触发系统的兼容留边。
                let requested = if smallest_width >= 600 { -1 } else { requested };
                env.call_method(
                    &context,
                    "setRequestedOrientation",
                    "(I)V",
                    &[JValue::Int(requested)],
                )?;
                return Ok(());
            }
            match env.call_method(
                &context,
                "getBaseContext",
                "()Landroid/content/Context;",
                &[],
            ) {
                Ok(base) => context = base.l()?,
                Err(_) => return Ok(()),
            }
        }
        Ok(())
    }

    Rc::new(|cx: nsh::ComponentContext| {
        let view = cx.with_env(|env| {
            let view = env.new_object(
                "android/view/View",
                "(Landroid/content/Context;)V",
                &[JValue::Object(cx.android_context().as_obj())],
            )?;
            env.new_global_ref(view)
        });
        Box::new(Facing {
            view: view.expect("a view asks the window to turn"),
        }) as Box<dyn nsh::NativeComponent>
    })
}

/// The element the player mounts: 1 dp, its only job is the screen rotation.
#[cfg(target_os = "android")]
pub fn element(landscape: Signal<bool>) -> impl IntoElement {
    nsh_core::element::native("orientation")
        .prop("mode", move || {
            if landscape.get() {
                "landscape"
            } else {
                "portrait"
            }
        })
        .w(px(1.0))
        .h(px(1.0))
        .absolute()
}

#[cfg(not(target_os = "android"))]
pub fn element(_landscape: Signal<bool>) -> impl IntoElement {
    view().w(px(0.0)).h(px(0.0))
}
