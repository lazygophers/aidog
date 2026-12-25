// A smaller stack than the 1 MiB default: the host allocates a fresh instance's whole memory
// for every call, inside its 10 ms limit.
fn main() {
    if std::env::var("CARGO_CFG_TARGET_ARCH").as_deref() == Ok("wasm32") {
        println!("cargo:rustc-link-arg-examples=-zstack-size=65536");
    }
}
