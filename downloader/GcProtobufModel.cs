using ProtoBuf;
using ProtoBuf.Meta;
using SteamKit2.GC.CSGO.Internal;

namespace TfParser.Downloader;

// SteamKit's built-in protobuf model doesn't contain Game Coordinator messages, so we declare one
// listing every GC message we send or receive. Generated at compile time, so it works with native AOT.
#pragma warning disable PBN9001 // ProtoModel and ProtoSerializable are experimental
[ProtoModel]
[ProtoSerializable(typeof(CMsgClientHello))]
[ProtoSerializable(typeof(CMsgClientWelcome))]
[ProtoSerializable(typeof(CMsgGCCStrike15_v2_MatchListRequestFullGameInfo))]
[ProtoSerializable(typeof(CMsgGCCStrike15_v2_MatchList))]
[ProtoSerializable(typeof(CDataGCCStrike15_v2_MatchInfo))]
[ProtoSerializable(typeof(CMsgGCCStrike15_v2_ClientLogonFatalError))]
partial class GcProtobufModel : TypeModel
{
}
#pragma warning restore PBN9001
