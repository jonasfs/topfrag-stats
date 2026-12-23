//! The connection to the daemon: gRPC over HTTP/2 to localhost, through the generated
//! clients. Calls return `Result<_, Error>`, cloneable so they can travel in messages.

use std::fmt;
use std::sync::OnceLock;

use prost::Message as _;
use tonic::transport::{Channel, Endpoint};

use crate::rpc::pb;
use pb::library_service_client::LibraryServiceClient;
use pb::match_service_client::MatchServiceClient;
use pb::player_service_client::PlayerServiceClient;
use pb::steam_service_client::SteamServiceClient;
use pb::system_service_client::SystemServiceClient;

/// The daemon's address, set once at start.
pub static URL: OnceLock<String> = OnceLock::new();

/// A shared lazily-connecting channel: cheap to clone, reconnects by itself after the daemon
/// restarts.
pub fn channel() -> Channel {
    static CHANNEL: OnceLock<Channel> = OnceLock::new();
    CHANNEL
        .get_or_init(|| {
            Endpoint::from_shared(URL.get().cloned().unwrap_or_default())
                .expect("daemon URL")
                .connect_lazy()
        })
        .clone()
}

pub fn system() -> SystemServiceClient<Channel> {
    SystemServiceClient::new(channel())
}
pub fn library() -> LibraryServiceClient<Channel> {
    LibraryServiceClient::new(channel())
}
pub fn steam() -> SteamServiceClient<Channel> {
    SteamServiceClient::new(channel())
}
pub fn matches() -> MatchServiceClient<Channel> {
    MatchServiceClient::new(channel())
}
pub fn players() -> PlayerServiceClient<Channel> {
    PlayerServiceClient::new(channel())
}

/// A failed call: its code, the typed reason when the daemon gave one, and the developer
/// message, which the UI doesn't show as is.
#[derive(Debug, Clone)]
pub struct Error {
    pub code: tonic::Code,
    pub reason: pb::ErrorReason,
    pub message: String,
}

impl Error {
    /// Can't reach the daemon at all (not running, or restarting).
    pub fn unreachable(&self) -> bool {
        self.code == tonic::Code::Unavailable && self.reason == pb::ErrorReason::Unspecified
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{:?}: {}", self.code, self.message)
    }
}

/// google.rpc.Status, which carries the error details on the wire.
#[derive(Clone, PartialEq, prost::Message)]
struct RpcStatus {
    #[prost(int32, tag = "1")]
    code: i32,
    #[prost(string, tag = "2")]
    message: String,
    #[prost(message, repeated, tag = "3")]
    details: Vec<prost_types::Any>,
}

impl From<tonic::Status> for Error {
    fn from(s: tonic::Status) -> Self {
        let mut reason = pb::ErrorReason::Unspecified;
        if let Ok(st) = RpcStatus::decode(s.details()) {
            for d in st.details {
                if d.type_url.ends_with("tfparser.v1.ErrorDetail") {
                    if let Ok(detail) = pb::ErrorDetail::decode(d.value.as_slice()) {
                        reason = detail.reason();
                    }
                }
            }
        }
        let e = Error { code: s.code(), reason, message: s.message().to_string() };
        // Codes that mean something broke, rather than a refused request or a daemon that isn't
        // running, go to the debug file.
        if matches!(e.code, tonic::Code::Internal | tonic::Code::Unknown | tonic::Code::DataLoss | tonic::Code::Unimplemented)
            && e.reason == pb::ErrorReason::Unspecified
        {
            crate::debugfile::report("a call to the background service", format!("{:?}: {}", e.code, e.message));
        }
        e
    }
}

pub type Result<T> = std::result::Result<T, Error>;
