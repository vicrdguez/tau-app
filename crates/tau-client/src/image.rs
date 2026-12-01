use base64::{Engine as _, engine::general_purpose::STANDARD};
use serde::{Deserialize, Serialize};
use std::fmt;

pub(crate) const PNG_MIME_TYPE: &str = "image/png";
const PNG_SIGNATURE: &[u8] = b"\x89PNG\r\n\x1a\n";

/// An owned PNG snapshot. Serde represents it as padded standard base64.
#[derive(Clone, PartialEq, Eq, Serialize, Deserialize)]
#[serde(try_from = "String")]
pub struct PngSnapshot(String);

impl PngSnapshot {
    /// Copies already-encoded PNG bytes, rejecting a missing PNG signature.
    pub fn from_bytes(bytes: &[u8]) -> Option<Self> {
        bytes
            .starts_with(PNG_SIGNATURE)
            .then(|| Self(STANDARD.encode(bytes)))
    }

    pub fn bytes(&self) -> Vec<u8> {
        STANDARD.decode(&self.0).expect("validated base64")
    }
}

impl TryFrom<String> for PngSnapshot {
    type Error = &'static str;

    fn try_from(data: String) -> Result<Self, Self::Error> {
        let bytes = STANDARD.decode(&data).map_err(|_| "invalid PNG base64")?;
        if !bytes.starts_with(PNG_SIGNATURE) {
            return Err("missing PNG signature");
        }
        Ok(Self(data))
    }
}

impl fmt::Debug for PngSnapshot {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("PngSnapshot")
            .field("encoded_len", &self.0.len())
            .finish()
    }
}
