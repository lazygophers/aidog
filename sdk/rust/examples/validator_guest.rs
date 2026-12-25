//! ABI 1 guest for fixed-purpose identifier validation.

#[cfg(target_arch = "wasm32")]
mod guest {
    const CAPACITY: usize = 128;
    static mut INPUT: [u8; CAPACITY] = [0; CAPACITY];

    #[unsafe(no_mangle)]
    extern "C" fn alloc(length: i32) -> i32 {
        if length < 0 || length as usize > CAPACITY {
            return 0;
        }
        (&raw mut INPUT).cast::<u8>() as i32
    }

    fn validate(kind: &str, pointer: i32, length: i32) -> i64 {
        let valid = if pointer == alloc(length) && pointer != 0 {
            // The host writes the input to this instance's ABI buffer before calling a binding.
            let bytes = unsafe {
                std::slice::from_raw_parts((&raw const INPUT).cast::<u8>(), length as usize)
            };
            std::str::from_utf8(bytes)
                .is_ok_and(|value| aidog_middleware_sdk::validate(kind, value))
        } else {
            false
        };
        let result: &[u8] = if valid { b"true" } else { b"false" };
        ((result.as_ptr() as u64) << 32 | result.len() as u64) as i64
    }

    #[unsafe(no_mangle)]
    extern "C" fn check_luhn(pointer: i32, length: i32) -> i64 {
        validate("luhn", pointer, length)
    }

    #[unsafe(no_mangle)]
    extern "C" fn check_iban(pointer: i32, length: i32) -> i64 {
        validate("iban", pointer, length)
    }

    #[unsafe(no_mangle)]
    extern "C" fn check_cn_id(pointer: i32, length: i32) -> i64 {
        validate("cn_id", pointer, length)
    }
}
