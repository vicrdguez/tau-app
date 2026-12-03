use base64::{Engine as _, engine::general_purpose::STANDARD};
use ring::digest::{SHA256, digest};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{fmt, sync::Arc};

use crate::wire::{Refusal, RefusalCode};

pub(crate) fn not_sent(message: &str) -> Refusal {
    Refusal {
        code: RefusalCode::Other("attachment_not_sent".into()),
        message: message.into(),
        extra: Default::default(),
    }
}

pub(crate) const LIMIT: usize = 16 * 1024 * 1024;

#[derive(Clone, Debug, PartialEq, Eq, Hash, Serialize, Deserialize)]
pub struct AttachmentRef {
    pub id: String,
    pub name: String,
}

/// A captured file, independent of its source path. Only its name and bytes go in device storage.
#[derive(Clone, PartialEq, Eq, Serialize)]
pub struct AttachmentSnapshot {
    name: String,
    data: Arc<str>,
    #[serde(skip)]
    id: String,
    #[serde(skip)]
    len: usize,
}

impl AttachmentSnapshot {
    pub fn from_bytes(name: String, bytes: &[u8]) -> Result<Self, String> {
        if name.chars().any(|c| c.is_control() || c == '\\')
            || name.split('/').any(|part| matches!(part, "" | "." | ".."))
            || matches!(name.as_bytes(), [a, b':', ..] if a.is_ascii_alphabetic())
        {
            return Err(
                "Use a relative attachment name without control characters or parent directories."
                    .into(),
            );
        }
        if bytes.len() > LIMIT {
            return Err("File exceeds 16 MiB.".into());
        }
        let ext = if bytes.starts_with(b"\x89PNG\r\n\x1a\n") {
            "png"
        } else if std::str::from_utf8(bytes).is_ok() && !bytes.contains(&0) {
            "txt"
        } else {
            "bin"
        };
        Ok(Self {
            name,
            data: STANDARD.encode(bytes).into(),
            id: content_id(bytes, ext),
            len: bytes.len(),
        })
    }

    pub fn name(&self) -> &str {
        &self.name
    }
    pub fn len(&self) -> usize {
        self.len
    }
    pub fn is_empty(&self) -> bool {
        self.len == 0
    }
    pub fn reference(&self) -> AttachmentRef {
        AttachmentRef {
            name: self.name.clone(),
            id: self.id.clone(),
        }
    }
    pub fn bytes(&self) -> Vec<u8> {
        STANDARD.decode(&*self.data).expect("validated snapshot")
    }
    pub(crate) fn id(&self) -> &str {
        &self.id
    }
    pub(crate) fn mime(&self) -> &'static str {
        mime_for_id(&self.id).expect("generated snapshot ID")
    }
    pub(crate) fn data(&self) -> &str {
        &self.data
    }
    pub(crate) fn upload(&self, project: &crate::Project) -> Value {
        json!({"project":project,"mimeType":self.mime(),"data":self.data})
    }
}

impl fmt::Debug for AttachmentSnapshot {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("AttachmentSnapshot")
            .field("id", &self.id)
            .field("name", &self.name)
            .field("len", &self.len)
            .finish()
    }
}

impl<'de> Deserialize<'de> for AttachmentSnapshot {
    fn deserialize<D: serde::Deserializer<'de>>(d: D) -> Result<Self, D::Error> {
        #[derive(Deserialize)]
        struct Stored {
            name: String,
            data: String,
        }
        let Stored { name, data } = Stored::deserialize(d)?;
        let bytes = decode(&data).map_err(serde::de::Error::custom)?;
        Self::from_bytes(name, &bytes).map_err(serde::de::Error::custom)
    }
}

fn content_id(bytes: &[u8], ext: &str) -> String {
    use fmt::Write;
    let mut id = String::with_capacity(68);
    for byte in digest(&SHA256, bytes).as_ref() {
        write!(&mut id, "{byte:02x}").unwrap();
    }
    id.push('.');
    id.push_str(ext);
    id
}

pub(crate) fn mime_for_id(id: &str) -> Option<&'static str> {
    let (hash, ext) = id.split_once('.')?;
    if hash.len() != 64
        || !hash
            .bytes()
            .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
    {
        return None;
    }
    match ext {
        "png" => Some("image/png"),
        "txt" => Some("text/plain"),
        "bin" => Some("application/octet-stream"),
        _ => None,
    }
}

fn decode(data: &str) -> Result<Vec<u8>, String> {
    if data.len() > LIMIT.div_ceil(3) * 4 {
        return Err("File exceeds 16 MiB.".into());
    }
    let bytes = STANDARD
        .decode(data)
        .map_err(|_| "Invalid attachment encoding.")?;
    if bytes.len() > LIMIT {
        return Err("File exceeds 16 MiB.".into());
    }
    Ok(bytes)
}

pub(crate) fn received(id: &str, reply: &Value) -> Result<Vec<u8>, String> {
    let mime = mime_for_id(id).ok_or("Invalid attachment ID.")?;
    if reply["mimeType"].as_str() != Some(mime) {
        return Err("Unexpected attachment type.".into());
    }
    let bytes = decode(reply["data"].as_str().ok_or("Missing attachment data.")?)?;
    if content_id(&bytes, &id[65..]) != id {
        return Err("Attachment does not match its ID.".into());
    }
    Ok(bytes)
}
