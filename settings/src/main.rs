mod app;
mod helper;
mod page;

pub const HELPER: &str = "bin/tailsplit-service";

fn main() {
    if std::env::var_os("GIZLET_WINDOW").is_none() {
        std::env::set_var("GIZLET_WINDOW", "640x480");
    }
    rayui::run(app::Settings::new(helper::helper_path()));
}
