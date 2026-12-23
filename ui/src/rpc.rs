//! The daemon's RPC API, generated from the .proto files by build.rs.

#[allow(clippy::all)]
pub mod pb {
    tonic::include_proto!("tfparser.v1");
}
