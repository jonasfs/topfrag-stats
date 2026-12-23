using System.Buffers.Binary;
using System.Numerics;
using System.Text;

namespace TfParser.Downloader;

/// <summary>
/// A decoded CS match sharing code (e.g. "CSGO-GADqf-jjyJ8-cSP2r-smZRo-TO2xK").
/// The code is a base-57 encoding of 18 bytes: match ID, outcome ID and token, little-endian.
/// </summary>
public readonly record struct ShareCode(ulong MatchId, ulong OutcomeId, ushort Token)
{
    const string Alphabet = "ABCDEFGHJKLMNOPQRSTUVWXYZabcdefhijkmnopqrstuvwxyz23456789";
    const int ByteLength = 18;

    public static ShareCode Decode(string code)
    {
        var chars = code.Trim();
        if (chars.StartsWith("CSGO-", StringComparison.Ordinal))
        {
            chars = chars[5..];
        }
        chars = chars.Replace("-", "");
        if (chars.Length != 25)
        {
            throw new FormatException($"Share code must have 25 characters, got {chars.Length}.");
        }

        var value = BigInteger.Zero;
        for (var i = chars.Length - 1; i >= 0; i--)
        {
            var digit = Alphabet.IndexOf(chars[i]);
            if (digit < 0)
            {
                throw new FormatException($"Invalid character '{chars[i]}' in share code.");
            }
            value = value * Alphabet.Length + digit;
        }

        var raw = value.ToByteArray(isUnsigned: true, isBigEndian: true);
        if (raw.Length > ByteLength)
        {
            throw new FormatException("Share code value is too large.");
        }
        var bytes = new byte[ByteLength];
        raw.CopyTo(bytes, ByteLength - raw.Length);

        return new ShareCode(
            BinaryPrimitives.ReadUInt64LittleEndian(bytes.AsSpan(0, 8)),
            BinaryPrimitives.ReadUInt64LittleEndian(bytes.AsSpan(8, 8)),
            BinaryPrimitives.ReadUInt16LittleEndian(bytes.AsSpan(16, 2)));
    }

    public string Encode()
    {
        var bytes = new byte[ByteLength];
        BinaryPrimitives.WriteUInt64LittleEndian(bytes.AsSpan(0, 8), MatchId);
        BinaryPrimitives.WriteUInt64LittleEndian(bytes.AsSpan(8, 8), OutcomeId);
        BinaryPrimitives.WriteUInt16LittleEndian(bytes.AsSpan(16, 2), Token);

        var value = new BigInteger(bytes, isUnsigned: true, isBigEndian: true);
        var sb = new StringBuilder("CSGO");
        for (var i = 0; i < 25; i++)
        {
            if (i % 5 == 0)
            {
                sb.Append('-');
            }
            sb.Append(Alphabet[(int)(value % Alphabet.Length)]);
            value /= Alphabet.Length;
        }
        return sb.ToString();
    }
}
