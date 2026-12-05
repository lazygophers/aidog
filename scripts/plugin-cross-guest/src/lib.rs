use serde_json::{json, Value};

#[no_mangle]
pub extern "C" fn alloc(len: usize) -> *mut u8 {
    let bytes = vec![0u8; len].into_boxed_slice();
    Box::into_raw(bytes) as *mut u8
}

fn identity(ptr: u32, len: u32) -> u64 {
    (u64::from(ptr) << 32) | u64::from(len)
}

macro_rules! exports {
    ($($name:ident),*) => {$(
        #[no_mangle]
        pub extern "C" fn $name(ptr: u32, len: u32) -> u64 { identity(ptr, len) }
    )*};
}
exports!(convert_request_claude_code, convert_request_codex_tui, convert_request_default,
    convert_response_codex_tui, convert_response_default);

#[no_mangle]
pub extern "C" fn parse_sse_claude_code(ptr: u32, len: u32) -> u64 {
    let bytes = unsafe { std::slice::from_raw_parts(ptr as *const u8, len as usize) };
    let event: Value = serde_json::from_slice(bytes).unwrap();
    let output = if event["event"] == "plugin_text" {
        let data: Value = serde_json::from_str(event["data"].as_str().unwrap()).unwrap();
        json!([
            {"type":"start", "id":"plugin-stream", "model":"demo-model"},
            {"type":"delta", "text":format!("plugin: {}", data["text"].as_str().unwrap())}
        ])
    } else if event["event"] == "plugin_stop" {
        json!([{"type":"stop", "finish_reason":"stop"}])
    } else {
        json!([])
    };
    let result = serde_json::to_vec(&output).unwrap().into_boxed_slice();
    let len = result.len() as u32;
    let ptr = Box::into_raw(result) as *mut u8 as u32;
    identity(ptr, len)
}

#[no_mangle]
pub extern "C" fn convert_response_claude_code(ptr: u32, len: u32) -> u64 {
    let bytes = unsafe { std::slice::from_raw_parts(ptr as *const u8, len as usize) };
    let upstream: Value = serde_json::from_slice(bytes).unwrap();
    let choice = &upstream["choices"][0];
    let call = &choice["message"]["tool_calls"][0];
    let arguments: Value = serde_json::from_str(call["function"]["arguments"].as_str().unwrap()).unwrap();
    let output = json!({
        "id": upstream["id"], "type": "message", "role": "assistant", "model": upstream["model"],
        "content": [{"type":"tool_use", "id":call["id"], "name":call["function"]["name"], "input":arguments}],
        "stop_reason": match choice["finish_reason"].as_str().unwrap() { "tool_calls" => "tool_use", "stop" => "end_turn", "length" => "max_tokens", _ => "end_turn" },
        "stop_sequence": null,
        "usage": {"input_tokens":upstream["usage"]["prompt_tokens"], "output_tokens":upstream["usage"]["completion_tokens"]}
    });
    let result = serde_json::to_vec(&output).unwrap().into_boxed_slice();
    let len = result.len() as u32;
    let ptr = Box::into_raw(result) as *mut u8 as u32;
    identity(ptr, len)
}
