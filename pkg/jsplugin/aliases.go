package jsplugin

import "github.com/QuantumNous/new-api/pluginkit"

// The plugin API v1 contract, its documents, the plugin utilities and the
// moejs execution layer live in the pluginkit module. These names keep the
// package surface new-api code has always used.

type (
	Artifact               = pluginkit.Artifact
	AuthMeta               = pluginkit.AuthMeta
	AuthorMeta             = pluginkit.AuthorMeta
	BodyKind               = pluginkit.BodyKind
	Engine                 = pluginkit.Engine
	FetchRequest           = pluginkit.FetchRequest
	FetchResponse          = pluginkit.FetchResponse
	Fetcher                = pluginkit.Fetcher
	Fixture                = pluginkit.Fixture
	FixtureCase            = pluginkit.FixtureCase
	FixtureReport          = pluginkit.FixtureReport
	HookError              = pluginkit.HookError
	HostProtocolDefinition = pluginkit.HostProtocolDefinition
	HostProtocolOperation  = pluginkit.HostProtocolOperation
	JSONState              = pluginkit.JSONState
	LoadedPlugin           = pluginkit.LoadedPlugin
	LocalizedText          = pluginkit.LocalizedText
	Meta                   = pluginkit.Meta
	Options                = pluginkit.Options
	ProtocolClaim          = pluginkit.ProtocolClaim
	ProtocolMode           = pluginkit.ProtocolMode
	ProtocolRequestContext = pluginkit.ProtocolRequestContext
	RawJSON                = pluginkit.RawJSON
	RequestDescriptor      = pluginkit.RequestDescriptor
	RequestPart            = pluginkit.RequestPart
	ResultError            = pluginkit.ResultError
	Route                  = pluginkit.Route
	RouteBinding           = pluginkit.RouteBinding
	RouteGroup             = pluginkit.RouteGroup
	RouteRequestContext    = pluginkit.RouteRequestContext
	RouteType              = pluginkit.RouteType
	SkippedRoute           = pluginkit.SkippedRoute
	SubmitResponse         = pluginkit.SubmitResponse
	TaskResult             = pluginkit.TaskResult
	UnknownMetaFieldError  = pluginkit.UnknownMetaFieldError
	UsageExample           = pluginkit.UsageExample
	UsageFieldSchema       = pluginkit.UsageFieldSchema
	UsageProfile           = pluginkit.UsageProfile
)

const (
	APIVersion1              = pluginkit.APIVersion1
	BodyForm                 = pluginkit.BodyForm
	BodyJSON                 = pluginkit.BodyJSON
	BodyMultipart            = pluginkit.BodyMultipart
	BodyNone                 = pluginkit.BodyNone
	CapabilityDurationAuto   = pluginkit.CapabilityDurationAuto
	CapabilityJSONClone      = pluginkit.CapabilityJSONClone
	CapabilityJSONOrder      = pluginkit.CapabilityJSONOrder
	CapabilitySubmitSSEDelta = pluginkit.CapabilitySubmitSSEDelta
	ChannelTypeNewAPI        = pluginkit.ChannelTypeNewAPI
	ChannelTypeTaskPlugin    = pluginkit.ChannelTypeTaskPlugin
	DefaultCallTimeout       = pluginkit.DefaultCallTimeout
	DefaultConcurrency       = pluginkit.DefaultConcurrency
	MaxFetchBodyBytes        = pluginkit.MaxFetchBodyBytes
	MaxIconDataURIBytes      = pluginkit.MaxIconDataURIBytes
	MaxJSONToolBytes         = pluginkit.MaxJSONToolBytes
	MaxMetaBaseURLLength     = pluginkit.MaxMetaBaseURLLength
	MaxPluginKeyLength       = pluginkit.MaxPluginKeyLength
	MaxTaskArtifacts         = pluginkit.MaxTaskArtifacts
	MaxUsageCount            = pluginkit.MaxUsageCount
	MaxUsageQuota            = pluginkit.MaxUsageQuota
	MaxUsageSeconds          = pluginkit.MaxUsageSeconds
	ProtocolOpenAIImage      = pluginkit.ProtocolOpenAIImage
	RouteTypeDynamic         = pluginkit.RouteTypeDynamic
	RouteTypeQuery           = pluginkit.RouteTypeQuery
	RouteTypeSubmit          = pluginkit.RouteTypeSubmit
	UpstreamKindNewAPI       = pluginkit.UpstreamKindNewAPI
	UpstreamKindVendor       = pluginkit.UpstreamKindVendor
)

var (
	ASCIIFold                   = pluginkit.ASCIIFold
	ClientRequestHeaders        = pluginkit.ClientRequestHeaders
	CloneUsageExamples          = pluginkit.CloneUsageExamples
	CloneUsageSchema            = pluginkit.CloneUsageSchema
	Compile                     = pluginkit.Compile
	CompilePlugin               = pluginkit.CompilePlugin
	ConvertJSON                 = pluginkit.ConvertJSON
	DecodeIconDataURI           = pluginkit.DecodeIconDataURI
	EncodeFilePlaceholders      = pluginkit.EncodeFilePlaceholders
	ErrCallAdmissionTimeout     = pluginkit.ErrCallAdmissionTimeout
	ErrSubmitClientResponse     = pluginkit.ErrSubmitClientResponse
	FileReference               = pluginkit.FileReference
	HasCapability               = pluginkit.HasCapability
	HookHTTPResponse            = pluginkit.HookHTTPResponse
	HostProtocol                = pluginkit.HostProtocol
	HostProtocols               = pluginkit.HostProtocols
	LookupHostProtocolOperation = pluginkit.LookupHostProtocolOperation
	NewAPIReservedKeys          = pluginkit.NewAPIReservedKeys
	NewJSONState                = pluginkit.NewJSONState
	NormalizeRouteMethod        = pluginkit.NormalizeRouteMethod
	NormalizeRoutePath          = pluginkit.NormalizeRoutePath
	ParseFileReference          = pluginkit.ParseFileReference
	PluginRouteBindings         = pluginkit.PluginRouteBindings
	ResolveRouteAction          = pluginkit.ResolveRouteAction
	RoutePathShape              = pluginkit.RoutePathShape
	SchemaV1                    = pluginkit.SchemaV1
	SupportsHostProtocol        = pluginkit.SupportsHostProtocol
	TypesV1                     = pluginkit.TypesV1
	UsesSubmitEventDelta        = pluginkit.UsesSubmitEventDelta
	ValidArtifactKey            = pluginkit.ValidArtifactKey
	ValidPluginKey              = pluginkit.ValidPluginKey
	ValidateArtifacts           = pluginkit.ValidateArtifacts
	ValidateIconImage           = pluginkit.ValidateIconImage
	ValidateJSONPath            = pluginkit.ValidateJSONPath
	ValidateRequestHeaders      = pluginkit.ValidateRequestHeaders
	ValidateRequestURL          = pluginkit.ValidateRequestURL
	ValidateV1Meta              = pluginkit.ValidateV1Meta
	WithFetcher                 = pluginkit.WithFetcher
)
