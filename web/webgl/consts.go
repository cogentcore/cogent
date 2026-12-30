// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"strconv"
	"strings"
)

// The constants of WebGL, with their standard names.
const (
	DEPTH_BUFFER_BIT                              = 0x100
	STENCIL_BUFFER_BIT                            = 0x400
	COLOR_BUFFER_BIT                              = 0x4000
	POINTS                                        = 0x0
	LINES                                         = 0x1
	LINE_LOOP                                     = 0x2
	LINE_STRIP                                    = 0x3
	TRIANGLES                                     = 0x4
	TRIANGLE_STRIP                                = 0x5
	TRIANGLE_FAN                                  = 0x6
	ZERO                                          = 0x0
	ONE                                           = 0x1
	SRC_COLOR                                     = 0x300
	ONE_MINUS_SRC_COLOR                           = 0x301
	SRC_ALPHA                                     = 0x302
	ONE_MINUS_SRC_ALPHA                           = 0x303
	DST_ALPHA                                     = 0x304
	ONE_MINUS_DST_ALPHA                           = 0x305
	DST_COLOR                                     = 0x306
	ONE_MINUS_DST_COLOR                           = 0x307
	SRC_ALPHA_SATURATE                            = 0x308
	FUNC_ADD                                      = 0x8006
	BLEND_EQUATION                                = 0x8009
	BLEND_EQUATION_RGB                            = 0x8009
	BLEND_EQUATION_ALPHA                          = 0x883D
	FUNC_SUBTRACT                                 = 0x800A
	FUNC_REVERSE_SUBTRACT                         = 0x800B
	BLEND_DST_RGB                                 = 0x80C8
	BLEND_SRC_RGB                                 = 0x80C9
	BLEND_DST_ALPHA                               = 0x80CA
	BLEND_SRC_ALPHA                               = 0x80CB
	CONSTANT_COLOR                                = 0x8001
	ONE_MINUS_CONSTANT_COLOR                      = 0x8002
	CONSTANT_ALPHA                                = 0x8003
	ONE_MINUS_CONSTANT_ALPHA                      = 0x8004
	BLEND_COLOR                                   = 0x8005
	ARRAY_BUFFER                                  = 0x8892
	ELEMENT_ARRAY_BUFFER                          = 0x8893
	ARRAY_BUFFER_BINDING                          = 0x8894
	ELEMENT_ARRAY_BUFFER_BINDING                  = 0x8895
	STREAM_DRAW                                   = 0x88E0
	STATIC_DRAW                                   = 0x88E4
	DYNAMIC_DRAW                                  = 0x88E8
	BUFFER_SIZE                                   = 0x8764
	BUFFER_USAGE                                  = 0x8765
	CURRENT_VERTEX_ATTRIB                         = 0x8626
	FRONT                                         = 0x404
	BACK                                          = 0x405
	FRONT_AND_BACK                                = 0x408
	TEXTURE_2D                                    = 0xDE1
	CULL_FACE                                     = 0xB44
	BLEND                                         = 0xBE2
	DITHER                                        = 0xBD0
	STENCIL_TEST                                  = 0xB90
	DEPTH_TEST                                    = 0xB71
	SCISSOR_TEST                                  = 0xC11
	POLYGON_OFFSET_FILL                           = 0x8037
	SAMPLE_ALPHA_TO_COVERAGE                      = 0x809E
	SAMPLE_COVERAGE                               = 0x80A0
	NO_ERROR                                      = 0x0
	INVALID_ENUM                                  = 0x500
	INVALID_VALUE                                 = 0x501
	INVALID_OPERATION                             = 0x502
	OUT_OF_MEMORY                                 = 0x505
	CW                                            = 0x900
	CCW                                           = 0x901
	LINE_WIDTH                                    = 0xB21
	ALIASED_POINT_SIZE_RANGE                      = 0x846D
	ALIASED_LINE_WIDTH_RANGE                      = 0x846E
	CULL_FACE_MODE                                = 0xB45
	FRONT_FACE                                    = 0xB46
	DEPTH_RANGE                                   = 0xB70
	DEPTH_WRITEMASK                               = 0xB72
	DEPTH_CLEAR_VALUE                             = 0xB73
	DEPTH_FUNC                                    = 0xB74
	STENCIL_CLEAR_VALUE                           = 0xB91
	STENCIL_FUNC                                  = 0xB92
	STENCIL_FAIL                                  = 0xB94
	STENCIL_PASS_DEPTH_FAIL                       = 0xB95
	STENCIL_PASS_DEPTH_PASS                       = 0xB96
	STENCIL_REF                                   = 0xB97
	STENCIL_VALUE_MASK                            = 0xB93
	STENCIL_WRITEMASK                             = 0xB98
	STENCIL_BACK_FUNC                             = 0x8800
	STENCIL_BACK_FAIL                             = 0x8801
	STENCIL_BACK_PASS_DEPTH_FAIL                  = 0x8802
	STENCIL_BACK_PASS_DEPTH_PASS                  = 0x8803
	STENCIL_BACK_REF                              = 0x8CA3
	STENCIL_BACK_VALUE_MASK                       = 0x8CA4
	STENCIL_BACK_WRITEMASK                        = 0x8CA5
	VIEWPORT                                      = 0xBA2
	SCISSOR_BOX                                   = 0xC10
	COLOR_CLEAR_VALUE                             = 0xC22
	COLOR_WRITEMASK                               = 0xC23
	UNPACK_ALIGNMENT                              = 0xCF5
	PACK_ALIGNMENT                                = 0xD05
	MAX_TEXTURE_SIZE                              = 0xD33
	MAX_VIEWPORT_DIMS                             = 0xD3A
	SUBPIXEL_BITS                                 = 0xD50
	RED_BITS                                      = 0xD52
	GREEN_BITS                                    = 0xD53
	BLUE_BITS                                     = 0xD54
	ALPHA_BITS                                    = 0xD55
	DEPTH_BITS                                    = 0xD56
	STENCIL_BITS                                  = 0xD57
	POLYGON_OFFSET_UNITS                          = 0x2A00
	POLYGON_OFFSET_FACTOR                         = 0x8038
	TEXTURE_BINDING_2D                            = 0x8069
	SAMPLE_BUFFERS                                = 0x80A8
	SAMPLES                                       = 0x80A9
	SAMPLE_COVERAGE_VALUE                         = 0x80AA
	SAMPLE_COVERAGE_INVERT                        = 0x80AB
	COMPRESSED_TEXTURE_FORMATS                    = 0x86A3
	DONT_CARE                                     = 0x1100
	FASTEST                                       = 0x1101
	NICEST                                        = 0x1102
	GENERATE_MIPMAP_HINT                          = 0x8192
	BYTE                                          = 0x1400
	UNSIGNED_BYTE                                 = 0x1401
	SHORT                                         = 0x1402
	UNSIGNED_SHORT                                = 0x1403
	INT                                           = 0x1404
	UNSIGNED_INT                                  = 0x1405
	FLOAT                                         = 0x1406
	DEPTH_COMPONENT                               = 0x1902
	ALPHA                                         = 0x1906
	RGB                                           = 0x1907
	RGBA                                          = 0x1908
	LUMINANCE                                     = 0x1909
	LUMINANCE_ALPHA                               = 0x190A
	UNSIGNED_SHORT_4_4_4_4                        = 0x8033
	UNSIGNED_SHORT_5_5_5_1                        = 0x8034
	UNSIGNED_SHORT_5_6_5                          = 0x8363
	FRAGMENT_SHADER                               = 0x8B30
	VERTEX_SHADER                                 = 0x8B31
	MAX_VERTEX_ATTRIBS                            = 0x8869
	MAX_VERTEX_UNIFORM_VECTORS                    = 0x8DFB
	MAX_VARYING_VECTORS                           = 0x8DFC
	MAX_COMBINED_TEXTURE_IMAGE_UNITS              = 0x8B4D
	MAX_VERTEX_TEXTURE_IMAGE_UNITS                = 0x8B4C
	MAX_TEXTURE_IMAGE_UNITS                       = 0x8872
	MAX_FRAGMENT_UNIFORM_VECTORS                  = 0x8DFD
	SHADER_TYPE                                   = 0x8B4F
	DELETE_STATUS                                 = 0x8B80
	LINK_STATUS                                   = 0x8B82
	VALIDATE_STATUS                               = 0x8B83
	ATTACHED_SHADERS                              = 0x8B85
	ACTIVE_UNIFORMS                               = 0x8B86
	ACTIVE_ATTRIBUTES                             = 0x8B89
	SHADING_LANGUAGE_VERSION                      = 0x8B8C
	CURRENT_PROGRAM                               = 0x8B8D
	NEVER                                         = 0x200
	LESS                                          = 0x201
	EQUAL                                         = 0x202
	LEQUAL                                        = 0x203
	GREATER                                       = 0x204
	NOTEQUAL                                      = 0x205
	GEQUAL                                        = 0x206
	ALWAYS                                        = 0x207
	KEEP                                          = 0x1E00
	REPLACE                                       = 0x1E01
	INCR                                          = 0x1E02
	DECR                                          = 0x1E03
	INVERT                                        = 0x150A
	INCR_WRAP                                     = 0x8507
	DECR_WRAP                                     = 0x8508
	VENDOR                                        = 0x1F00
	RENDERER                                      = 0x1F01
	VERSION                                       = 0x1F02
	NEAREST                                       = 0x2600
	LINEAR                                        = 0x2601
	NEAREST_MIPMAP_NEAREST                        = 0x2700
	LINEAR_MIPMAP_NEAREST                         = 0x2701
	NEAREST_MIPMAP_LINEAR                         = 0x2702
	LINEAR_MIPMAP_LINEAR                          = 0x2703
	TEXTURE_MAG_FILTER                            = 0x2800
	TEXTURE_MIN_FILTER                            = 0x2801
	TEXTURE_WRAP_S                                = 0x2802
	TEXTURE_WRAP_T                                = 0x2803
	TEXTURE                                       = 0x1702
	TEXTURE_CUBE_MAP                              = 0x8513
	TEXTURE_BINDING_CUBE_MAP                      = 0x8514
	TEXTURE_CUBE_MAP_POSITIVE_X                   = 0x8515
	TEXTURE_CUBE_MAP_NEGATIVE_X                   = 0x8516
	TEXTURE_CUBE_MAP_POSITIVE_Y                   = 0x8517
	TEXTURE_CUBE_MAP_NEGATIVE_Y                   = 0x8518
	TEXTURE_CUBE_MAP_POSITIVE_Z                   = 0x8519
	TEXTURE_CUBE_MAP_NEGATIVE_Z                   = 0x851A
	MAX_CUBE_MAP_TEXTURE_SIZE                     = 0x851C
	TEXTURE0                                      = 0x84C0
	TEXTURE1                                      = 0x84C1
	TEXTURE2                                      = 0x84C2
	TEXTURE3                                      = 0x84C3
	TEXTURE4                                      = 0x84C4
	TEXTURE5                                      = 0x84C5
	TEXTURE6                                      = 0x84C6
	TEXTURE7                                      = 0x84C7
	TEXTURE8                                      = 0x84C8
	TEXTURE9                                      = 0x84C9
	TEXTURE10                                     = 0x84CA
	TEXTURE11                                     = 0x84CB
	TEXTURE12                                     = 0x84CC
	TEXTURE13                                     = 0x84CD
	TEXTURE14                                     = 0x84CE
	TEXTURE15                                     = 0x84CF
	TEXTURE16                                     = 0x84D0
	TEXTURE17                                     = 0x84D1
	TEXTURE18                                     = 0x84D2
	TEXTURE19                                     = 0x84D3
	TEXTURE20                                     = 0x84D4
	TEXTURE21                                     = 0x84D5
	TEXTURE22                                     = 0x84D6
	TEXTURE23                                     = 0x84D7
	TEXTURE24                                     = 0x84D8
	TEXTURE25                                     = 0x84D9
	TEXTURE26                                     = 0x84DA
	TEXTURE27                                     = 0x84DB
	TEXTURE28                                     = 0x84DC
	TEXTURE29                                     = 0x84DD
	TEXTURE30                                     = 0x84DE
	TEXTURE31                                     = 0x84DF
	ACTIVE_TEXTURE                                = 0x84E0
	REPEAT                                        = 0x2901
	CLAMP_TO_EDGE                                 = 0x812F
	MIRRORED_REPEAT                               = 0x8370
	FLOAT_VEC2                                    = 0x8B50
	FLOAT_VEC3                                    = 0x8B51
	FLOAT_VEC4                                    = 0x8B52
	INT_VEC2                                      = 0x8B53
	INT_VEC3                                      = 0x8B54
	INT_VEC4                                      = 0x8B55
	BOOL                                          = 0x8B56
	BOOL_VEC2                                     = 0x8B57
	BOOL_VEC3                                     = 0x8B58
	BOOL_VEC4                                     = 0x8B59
	FLOAT_MAT2                                    = 0x8B5A
	FLOAT_MAT3                                    = 0x8B5B
	FLOAT_MAT4                                    = 0x8B5C
	SAMPLER_2D                                    = 0x8B5E
	SAMPLER_CUBE                                  = 0x8B60
	VERTEX_ATTRIB_ARRAY_ENABLED                   = 0x8622
	VERTEX_ATTRIB_ARRAY_SIZE                      = 0x8623
	VERTEX_ATTRIB_ARRAY_STRIDE                    = 0x8624
	VERTEX_ATTRIB_ARRAY_TYPE                      = 0x8625
	VERTEX_ATTRIB_ARRAY_NORMALIZED                = 0x886A
	VERTEX_ATTRIB_ARRAY_POINTER                   = 0x8645
	VERTEX_ATTRIB_ARRAY_BUFFER_BINDING            = 0x889F
	IMPLEMENTATION_COLOR_READ_TYPE                = 0x8B9A
	IMPLEMENTATION_COLOR_READ_FORMAT              = 0x8B9B
	COMPILE_STATUS                                = 0x8B81
	LOW_FLOAT                                     = 0x8DF0
	MEDIUM_FLOAT                                  = 0x8DF1
	HIGH_FLOAT                                    = 0x8DF2
	LOW_INT                                       = 0x8DF3
	MEDIUM_INT                                    = 0x8DF4
	HIGH_INT                                      = 0x8DF5
	FRAMEBUFFER                                   = 0x8D40
	RENDERBUFFER                                  = 0x8D41
	RGBA4                                         = 0x8056
	RGB5_A1                                       = 0x8057
	RGB565                                        = 0x8D62
	DEPTH_COMPONENT16                             = 0x81A5
	STENCIL_INDEX8                                = 0x8D48
	DEPTH_STENCIL                                 = 0x84F9
	RENDERBUFFER_WIDTH                            = 0x8D42
	RENDERBUFFER_HEIGHT                           = 0x8D43
	RENDERBUFFER_INTERNAL_FORMAT                  = 0x8D44
	RENDERBUFFER_RED_SIZE                         = 0x8D50
	RENDERBUFFER_GREEN_SIZE                       = 0x8D51
	RENDERBUFFER_BLUE_SIZE                        = 0x8D52
	RENDERBUFFER_ALPHA_SIZE                       = 0x8D53
	RENDERBUFFER_DEPTH_SIZE                       = 0x8D54
	RENDERBUFFER_STENCIL_SIZE                     = 0x8D55
	FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE            = 0x8CD0
	FRAMEBUFFER_ATTACHMENT_OBJECT_NAME            = 0x8CD1
	FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL          = 0x8CD2
	FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE  = 0x8CD3
	COLOR_ATTACHMENT0                             = 0x8CE0
	DEPTH_ATTACHMENT                              = 0x8D00
	STENCIL_ATTACHMENT                            = 0x8D20
	DEPTH_STENCIL_ATTACHMENT                      = 0x821A
	NONE                                          = 0x0
	FRAMEBUFFER_COMPLETE                          = 0x8CD5
	FRAMEBUFFER_INCOMPLETE_ATTACHMENT             = 0x8CD6
	FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT     = 0x8CD7
	FRAMEBUFFER_INCOMPLETE_DIMENSIONS             = 0x8CD9
	FRAMEBUFFER_UNSUPPORTED                       = 0x8CDD
	FRAMEBUFFER_BINDING                           = 0x8CA6
	RENDERBUFFER_BINDING                          = 0x8CA7
	MAX_RENDERBUFFER_SIZE                         = 0x84E8
	INVALID_FRAMEBUFFER_OPERATION                 = 0x506
	UNPACK_FLIP_Y_WEBGL                           = 0x9240
	UNPACK_PREMULTIPLY_ALPHA_WEBGL                = 0x9241
	CONTEXT_LOST_WEBGL                            = 0x9242
	UNPACK_COLORSPACE_CONVERSION_WEBGL            = 0x9243
	BROWSER_DEFAULT_WEBGL                         = 0x9244
	RGB8                                          = 0x8051
	RGBA8                                         = 0x8058
	READ_BUFFER                                   = 0xC02
	UNPACK_ROW_LENGTH                             = 0xCF2
	UNPACK_SKIP_ROWS                              = 0xCF3
	UNPACK_SKIP_PIXELS                            = 0xCF4
	PACK_ROW_LENGTH                               = 0xD02
	PACK_SKIP_ROWS                                = 0xD03
	PACK_SKIP_PIXELS                              = 0xD04
	COLOR                                         = 0x1800
	DEPTH                                         = 0x1801
	STENCIL                                       = 0x1802
	RED                                           = 0x1903
	RGB10_A2                                      = 0x8059
	TEXTURE_BINDING_3D                            = 0x806A
	UNPACK_SKIP_IMAGES                            = 0x806D
	UNPACK_IMAGE_HEIGHT                           = 0x806E
	TEXTURE_3D                                    = 0x806F
	TEXTURE_WRAP_R                                = 0x8072
	MAX_3D_TEXTURE_SIZE                           = 0x8073
	UNSIGNED_INT_2_10_10_10_REV                   = 0x8368
	MAX_ELEMENTS_VERTICES                         = 0x80E8
	MAX_ELEMENTS_INDICES                          = 0x80E9
	TEXTURE_MIN_LOD                               = 0x813A
	TEXTURE_MAX_LOD                               = 0x813B
	TEXTURE_BASE_LEVEL                            = 0x813C
	TEXTURE_MAX_LEVEL                             = 0x813D
	MIN                                           = 0x8007
	MAX                                           = 0x8008
	DEPTH_COMPONENT24                             = 0x81A6
	MAX_TEXTURE_LOD_BIAS                          = 0x84FD
	TEXTURE_COMPARE_MODE                          = 0x884C
	TEXTURE_COMPARE_FUNC                          = 0x884D
	CURRENT_QUERY                                 = 0x8865
	QUERY_RESULT                                  = 0x8866
	QUERY_RESULT_AVAILABLE                        = 0x8867
	STREAM_READ                                   = 0x88E1
	STREAM_COPY                                   = 0x88E2
	STATIC_READ                                   = 0x88E5
	STATIC_COPY                                   = 0x88E6
	DYNAMIC_READ                                  = 0x88E9
	DYNAMIC_COPY                                  = 0x88EA
	MAX_DRAW_BUFFERS                              = 0x8824
	DRAW_BUFFER0                                  = 0x8825
	DRAW_BUFFER1                                  = 0x8826
	DRAW_BUFFER2                                  = 0x8827
	DRAW_BUFFER3                                  = 0x8828
	DRAW_BUFFER4                                  = 0x8829
	DRAW_BUFFER5                                  = 0x882A
	DRAW_BUFFER6                                  = 0x882B
	DRAW_BUFFER7                                  = 0x882C
	DRAW_BUFFER8                                  = 0x882D
	DRAW_BUFFER9                                  = 0x882E
	DRAW_BUFFER10                                 = 0x882F
	DRAW_BUFFER11                                 = 0x8830
	DRAW_BUFFER12                                 = 0x8831
	DRAW_BUFFER13                                 = 0x8832
	DRAW_BUFFER14                                 = 0x8833
	DRAW_BUFFER15                                 = 0x8834
	MAX_FRAGMENT_UNIFORM_COMPONENTS               = 0x8B49
	MAX_VERTEX_UNIFORM_COMPONENTS                 = 0x8B4A
	SAMPLER_3D                                    = 0x8B5F
	SAMPLER_2D_SHADOW                             = 0x8B62
	FRAGMENT_SHADER_DERIVATIVE_HINT               = 0x8B8B
	PIXEL_PACK_BUFFER                             = 0x88EB
	PIXEL_UNPACK_BUFFER                           = 0x88EC
	PIXEL_PACK_BUFFER_BINDING                     = 0x88ED
	PIXEL_UNPACK_BUFFER_BINDING                   = 0x88EF
	FLOAT_MAT2x3                                  = 0x8B65
	FLOAT_MAT2x4                                  = 0x8B66
	FLOAT_MAT3x2                                  = 0x8B67
	FLOAT_MAT3x4                                  = 0x8B68
	FLOAT_MAT4x2                                  = 0x8B69
	FLOAT_MAT4x3                                  = 0x8B6A
	SRGB                                          = 0x8C40
	SRGB8                                         = 0x8C41
	SRGB8_ALPHA8                                  = 0x8C43
	COMPARE_REF_TO_TEXTURE                        = 0x884E
	RGBA32F                                       = 0x8814
	RGB32F                                        = 0x8815
	RGBA16F                                       = 0x881A
	RGB16F                                        = 0x881B
	VERTEX_ATTRIB_ARRAY_INTEGER                   = 0x88FD
	MAX_ARRAY_TEXTURE_LAYERS                      = 0x88FF
	MIN_PROGRAM_TEXEL_OFFSET                      = 0x8904
	MAX_PROGRAM_TEXEL_OFFSET                      = 0x8905
	MAX_VARYING_COMPONENTS                        = 0x8B4B
	TEXTURE_2D_ARRAY                              = 0x8C1A
	TEXTURE_BINDING_2D_ARRAY                      = 0x8C1D
	R11F_G11F_B10F                                = 0x8C3A
	UNSIGNED_INT_10F_11F_11F_REV                  = 0x8C3B
	RGB9_E5                                       = 0x8C3D
	UNSIGNED_INT_5_9_9_9_REV                      = 0x8C3E
	TRANSFORM_FEEDBACK_BUFFER_MODE                = 0x8C7F
	MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS    = 0x8C80
	TRANSFORM_FEEDBACK_VARYINGS                   = 0x8C83
	TRANSFORM_FEEDBACK_BUFFER_START               = 0x8C84
	TRANSFORM_FEEDBACK_BUFFER_SIZE                = 0x8C85
	TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN         = 0x8C88
	RASTERIZER_DISCARD                            = 0x8C89
	MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS = 0x8C8A
	MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS       = 0x8C8B
	INTERLEAVED_ATTRIBS                           = 0x8C8C
	SEPARATE_ATTRIBS                              = 0x8C8D
	TRANSFORM_FEEDBACK_BUFFER                     = 0x8C8E
	TRANSFORM_FEEDBACK_BUFFER_BINDING             = 0x8C8F
	RGBA32UI                                      = 0x8D70
	RGB32UI                                       = 0x8D71
	RGBA16UI                                      = 0x8D76
	RGB16UI                                       = 0x8D77
	RGBA8UI                                       = 0x8D7C
	RGB8UI                                        = 0x8D7D
	RGBA32I                                       = 0x8D82
	RGB32I                                        = 0x8D83
	RGBA16I                                       = 0x8D88
	RGB16I                                        = 0x8D89
	RGBA8I                                        = 0x8D8E
	RGB8I                                         = 0x8D8F
	RED_INTEGER                                   = 0x8D94
	RGB_INTEGER                                   = 0x8D98
	RGBA_INTEGER                                  = 0x8D99
	SAMPLER_2D_ARRAY                              = 0x8DC1
	SAMPLER_2D_ARRAY_SHADOW                       = 0x8DC4
	SAMPLER_CUBE_SHADOW                           = 0x8DC5
	UNSIGNED_INT_VEC2                             = 0x8DC6
	UNSIGNED_INT_VEC3                             = 0x8DC7
	UNSIGNED_INT_VEC4                             = 0x8DC8
	INT_SAMPLER_2D                                = 0x8DCA
	INT_SAMPLER_3D                                = 0x8DCB
	INT_SAMPLER_CUBE                              = 0x8DCC
	INT_SAMPLER_2D_ARRAY                          = 0x8DCF
	UNSIGNED_INT_SAMPLER_2D                       = 0x8DD2
	UNSIGNED_INT_SAMPLER_3D                       = 0x8DD3
	UNSIGNED_INT_SAMPLER_CUBE                     = 0x8DD4
	UNSIGNED_INT_SAMPLER_2D_ARRAY                 = 0x8DD7
	DEPTH_COMPONENT32F                            = 0x8CAC
	DEPTH32F_STENCIL8                             = 0x8CAD
	FLOAT_32_UNSIGNED_INT_24_8_REV                = 0x8DAD
	FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING         = 0x8210
	FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE         = 0x8211
	FRAMEBUFFER_ATTACHMENT_RED_SIZE               = 0x8212
	FRAMEBUFFER_ATTACHMENT_GREEN_SIZE             = 0x8213
	FRAMEBUFFER_ATTACHMENT_BLUE_SIZE              = 0x8214
	FRAMEBUFFER_ATTACHMENT_ALPHA_SIZE             = 0x8215
	FRAMEBUFFER_ATTACHMENT_DEPTH_SIZE             = 0x8216
	FRAMEBUFFER_ATTACHMENT_STENCIL_SIZE           = 0x8217
	FRAMEBUFFER_DEFAULT                           = 0x8218
	UNSIGNED_INT_24_8                             = 0x84FA
	DEPTH24_STENCIL8                              = 0x88F0
	UNSIGNED_NORMALIZED                           = 0x8C17
	DRAW_FRAMEBUFFER_BINDING                      = 0x8CA6
	READ_FRAMEBUFFER                              = 0x8CA8
	DRAW_FRAMEBUFFER                              = 0x8CA9
	READ_FRAMEBUFFER_BINDING                      = 0x8CAA
	RENDERBUFFER_SAMPLES                          = 0x8CAB
	FRAMEBUFFER_ATTACHMENT_TEXTURE_LAYER          = 0x8CD4
	MAX_COLOR_ATTACHMENTS                         = 0x8CDF
	COLOR_ATTACHMENT1                             = 0x8CE1
	COLOR_ATTACHMENT2                             = 0x8CE2
	COLOR_ATTACHMENT3                             = 0x8CE3
	COLOR_ATTACHMENT4                             = 0x8CE4
	COLOR_ATTACHMENT5                             = 0x8CE5
	COLOR_ATTACHMENT6                             = 0x8CE6
	COLOR_ATTACHMENT7                             = 0x8CE7
	COLOR_ATTACHMENT8                             = 0x8CE8
	COLOR_ATTACHMENT9                             = 0x8CE9
	COLOR_ATTACHMENT10                            = 0x8CEA
	COLOR_ATTACHMENT11                            = 0x8CEB
	COLOR_ATTACHMENT12                            = 0x8CEC
	COLOR_ATTACHMENT13                            = 0x8CED
	COLOR_ATTACHMENT14                            = 0x8CEE
	COLOR_ATTACHMENT15                            = 0x8CEF
	FRAMEBUFFER_INCOMPLETE_MULTISAMPLE            = 0x8D56
	MAX_SAMPLES                                   = 0x8D57
	HALF_FLOAT                                    = 0x140B
	RG                                            = 0x8227
	RG_INTEGER                                    = 0x8228
	R8                                            = 0x8229
	RG8                                           = 0x822B
	R16F                                          = 0x822D
	R32F                                          = 0x822E
	RG16F                                         = 0x822F
	RG32F                                         = 0x8230
	R8I                                           = 0x8231
	R8UI                                          = 0x8232
	R16I                                          = 0x8233
	R16UI                                         = 0x8234
	R32I                                          = 0x8235
	R32UI                                         = 0x8236
	RG8I                                          = 0x8237
	RG8UI                                         = 0x8238
	RG16I                                         = 0x8239
	RG16UI                                        = 0x823A
	RG32I                                         = 0x823B
	RG32UI                                        = 0x823C
	VERTEX_ARRAY_BINDING                          = 0x85B5
	R8_SNORM                                      = 0x8F94
	RG8_SNORM                                     = 0x8F95
	RGB8_SNORM                                    = 0x8F96
	RGBA8_SNORM                                   = 0x8F97
	SIGNED_NORMALIZED                             = 0x8F9C
	COPY_READ_BUFFER                              = 0x8F36
	COPY_WRITE_BUFFER                             = 0x8F37
	COPY_READ_BUFFER_BINDING                      = 0x8F36
	COPY_WRITE_BUFFER_BINDING                     = 0x8F37
	UNIFORM_BUFFER                                = 0x8A11
	UNIFORM_BUFFER_BINDING                        = 0x8A28
	UNIFORM_BUFFER_START                          = 0x8A29
	UNIFORM_BUFFER_SIZE                           = 0x8A2A
	MAX_VERTEX_UNIFORM_BLOCKS                     = 0x8A2B
	MAX_FRAGMENT_UNIFORM_BLOCKS                   = 0x8A2D
	MAX_COMBINED_UNIFORM_BLOCKS                   = 0x8A2E
	MAX_UNIFORM_BUFFER_BINDINGS                   = 0x8A2F
	MAX_UNIFORM_BLOCK_SIZE                        = 0x8A30
	MAX_COMBINED_VERTEX_UNIFORM_COMPONENTS        = 0x8A31
	MAX_COMBINED_FRAGMENT_UNIFORM_COMPONENTS      = 0x8A33
	UNIFORM_BUFFER_OFFSET_ALIGNMENT               = 0x8A34
	ACTIVE_UNIFORM_BLOCKS                         = 0x8A36
	UNIFORM_TYPE                                  = 0x8A37
	UNIFORM_SIZE                                  = 0x8A38
	UNIFORM_BLOCK_INDEX                           = 0x8A3A
	UNIFORM_OFFSET                                = 0x8A3B
	UNIFORM_ARRAY_STRIDE                          = 0x8A3C
	UNIFORM_MATRIX_STRIDE                         = 0x8A3D
	UNIFORM_IS_ROW_MAJOR                          = 0x8A3E
	UNIFORM_BLOCK_BINDING                         = 0x8A3F
	UNIFORM_BLOCK_DATA_SIZE                       = 0x8A40
	UNIFORM_BLOCK_ACTIVE_UNIFORMS                 = 0x8A42
	UNIFORM_BLOCK_ACTIVE_UNIFORM_INDICES          = 0x8A43
	UNIFORM_BLOCK_REFERENCED_BY_VERTEX_SHADER     = 0x8A44
	UNIFORM_BLOCK_REFERENCED_BY_FRAGMENT_SHADER   = 0x8A46
	INVALID_INDEX                                 = 0xFFFFFFFF
	MAX_VERTEX_OUTPUT_COMPONENTS                  = 0x9122
	MAX_FRAGMENT_INPUT_COMPONENTS                 = 0x9125
	MAX_SERVER_WAIT_TIMEOUT                       = 0x9111
	OBJECT_TYPE                                   = 0x9112
	SYNC_CONDITION                                = 0x9113
	SYNC_STATUS                                   = 0x9114
	SYNC_FLAGS                                    = 0x9115
	SYNC_FENCE                                    = 0x9116
	SYNC_GPU_COMMANDS_COMPLETE                    = 0x9117
	UNSIGNALED                                    = 0x9118
	SIGNALED                                      = 0x9119
	ALREADY_SIGNALED                              = 0x911A
	TIMEOUT_EXPIRED                               = 0x911B
	CONDITION_SATISFIED                           = 0x911C
	WAIT_FAILED                                   = 0x911D
	SYNC_FLUSH_COMMANDS_BIT                       = 0x1
	VERTEX_ATTRIB_ARRAY_DIVISOR                   = 0x88FE
	ANY_SAMPLES_PASSED                            = 0x8C2F
	ANY_SAMPLES_PASSED_CONSERVATIVE               = 0x8D6A
	SAMPLER_BINDING                               = 0x8919
	RGB10_A2UI                                    = 0x906F
	INT_2_10_10_10_REV                            = 0x8D9F
	TRANSFORM_FEEDBACK                            = 0x8E22
	TRANSFORM_FEEDBACK_PAUSED                     = 0x8E23
	TRANSFORM_FEEDBACK_ACTIVE                     = 0x8E24
	TRANSFORM_FEEDBACK_BINDING                    = 0x8E25
	TEXTURE_IMMUTABLE_FORMAT                      = 0x912F
	MAX_ELEMENT_INDEX                             = 0x8D6B
	TEXTURE_IMMUTABLE_LEVELS                      = 0x82DF
	MAX_CLIENT_WAIT_TIMEOUT_WEBGL                 = 0x9247

	// those of extensions
	HALF_FLOAT_OES                 = 0x8D61
	TEXTURE_MAX_ANISOTROPY_EXT     = 0x84FE
	MAX_TEXTURE_MAX_ANISOTROPY_EXT = 0x84FF
	UNMASKED_VENDOR_WEBGL          = 0x9245
	UNMASKED_RENDERER_WEBGL        = 0x9246
)

// constants1 has the constants of WebGL 1, and constants2 those that WebGL 2
// adds.
const (
	constants1 = `DEPTH_BUFFER_BIT 256,STENCIL_BUFFER_BIT 1024,COLOR_BUFFER_BIT 16384,POINTS 0,LINES 1,LINE_LOOP 2,LINE_STRIP 3,TRIANGLES 4,TRIANGLE_STRIP 5,
TRIANGLE_FAN 6,ZERO 0,ONE 1,SRC_COLOR 768,ONE_MINUS_SRC_COLOR 769,SRC_ALPHA 770,ONE_MINUS_SRC_ALPHA 771,DST_ALPHA 772,ONE_MINUS_DST_ALPHA 773,
DST_COLOR 774,ONE_MINUS_DST_COLOR 775,SRC_ALPHA_SATURATE 776,FUNC_ADD 32774,BLEND_EQUATION 32777,BLEND_EQUATION_RGB 32777,BLEND_EQUATION_ALPHA 34877,
FUNC_SUBTRACT 32778,FUNC_REVERSE_SUBTRACT 32779,BLEND_DST_RGB 32968,BLEND_SRC_RGB 32969,BLEND_DST_ALPHA 32970,BLEND_SRC_ALPHA 32971,
CONSTANT_COLOR 32769,ONE_MINUS_CONSTANT_COLOR 32770,CONSTANT_ALPHA 32771,ONE_MINUS_CONSTANT_ALPHA 32772,BLEND_COLOR 32773,ARRAY_BUFFER 34962,
ELEMENT_ARRAY_BUFFER 34963,ARRAY_BUFFER_BINDING 34964,ELEMENT_ARRAY_BUFFER_BINDING 34965,STREAM_DRAW 35040,STATIC_DRAW 35044,DYNAMIC_DRAW 35048,
BUFFER_SIZE 34660,BUFFER_USAGE 34661,CURRENT_VERTEX_ATTRIB 34342,FRONT 1028,BACK 1029,FRONT_AND_BACK 1032,TEXTURE_2D 3553,CULL_FACE 2884,BLEND 3042,
DITHER 3024,STENCIL_TEST 2960,DEPTH_TEST 2929,SCISSOR_TEST 3089,POLYGON_OFFSET_FILL 32823,SAMPLE_ALPHA_TO_COVERAGE 32926,SAMPLE_COVERAGE 32928,
NO_ERROR 0,INVALID_ENUM 1280,INVALID_VALUE 1281,INVALID_OPERATION 1282,OUT_OF_MEMORY 1285,CW 2304,CCW 2305,LINE_WIDTH 2849,
ALIASED_POINT_SIZE_RANGE 33901,ALIASED_LINE_WIDTH_RANGE 33902,CULL_FACE_MODE 2885,FRONT_FACE 2886,DEPTH_RANGE 2928,DEPTH_WRITEMASK 2930,
DEPTH_CLEAR_VALUE 2931,DEPTH_FUNC 2932,STENCIL_CLEAR_VALUE 2961,STENCIL_FUNC 2962,STENCIL_FAIL 2964,STENCIL_PASS_DEPTH_FAIL 2965,
STENCIL_PASS_DEPTH_PASS 2966,STENCIL_REF 2967,STENCIL_VALUE_MASK 2963,STENCIL_WRITEMASK 2968,STENCIL_BACK_FUNC 34816,STENCIL_BACK_FAIL 34817,
STENCIL_BACK_PASS_DEPTH_FAIL 34818,STENCIL_BACK_PASS_DEPTH_PASS 34819,STENCIL_BACK_REF 36003,STENCIL_BACK_VALUE_MASK 36004,
STENCIL_BACK_WRITEMASK 36005,VIEWPORT 2978,SCISSOR_BOX 3088,COLOR_CLEAR_VALUE 3106,COLOR_WRITEMASK 3107,UNPACK_ALIGNMENT 3317,PACK_ALIGNMENT 3333,
MAX_TEXTURE_SIZE 3379,MAX_VIEWPORT_DIMS 3386,SUBPIXEL_BITS 3408,RED_BITS 3410,GREEN_BITS 3411,BLUE_BITS 3412,ALPHA_BITS 3413,DEPTH_BITS 3414,
STENCIL_BITS 3415,POLYGON_OFFSET_UNITS 10752,POLYGON_OFFSET_FACTOR 32824,TEXTURE_BINDING_2D 32873,SAMPLE_BUFFERS 32936,SAMPLES 32937,
SAMPLE_COVERAGE_VALUE 32938,SAMPLE_COVERAGE_INVERT 32939,COMPRESSED_TEXTURE_FORMATS 34467,DONT_CARE 4352,FASTEST 4353,NICEST 4354,
GENERATE_MIPMAP_HINT 33170,BYTE 5120,UNSIGNED_BYTE 5121,SHORT 5122,UNSIGNED_SHORT 5123,INT 5124,UNSIGNED_INT 5125,FLOAT 5126,DEPTH_COMPONENT 6402,
ALPHA 6406,RGB 6407,RGBA 6408,LUMINANCE 6409,LUMINANCE_ALPHA 6410,UNSIGNED_SHORT_4_4_4_4 32819,UNSIGNED_SHORT_5_5_5_1 32820,UNSIGNED_SHORT_5_6_5 33635,
FRAGMENT_SHADER 35632,VERTEX_SHADER 35633,MAX_VERTEX_ATTRIBS 34921,MAX_VERTEX_UNIFORM_VECTORS 36347,MAX_VARYING_VECTORS 36348,
MAX_COMBINED_TEXTURE_IMAGE_UNITS 35661,MAX_VERTEX_TEXTURE_IMAGE_UNITS 35660,MAX_TEXTURE_IMAGE_UNITS 34930,MAX_FRAGMENT_UNIFORM_VECTORS 36349,
SHADER_TYPE 35663,DELETE_STATUS 35712,LINK_STATUS 35714,VALIDATE_STATUS 35715,ATTACHED_SHADERS 35717,ACTIVE_UNIFORMS 35718,ACTIVE_ATTRIBUTES 35721,
SHADING_LANGUAGE_VERSION 35724,CURRENT_PROGRAM 35725,NEVER 512,LESS 513,EQUAL 514,LEQUAL 515,GREATER 516,NOTEQUAL 517,GEQUAL 518,ALWAYS 519,KEEP 7680,
REPLACE 7681,INCR 7682,DECR 7683,INVERT 5386,INCR_WRAP 34055,DECR_WRAP 34056,VENDOR 7936,RENDERER 7937,VERSION 7938,NEAREST 9728,LINEAR 9729,
NEAREST_MIPMAP_NEAREST 9984,LINEAR_MIPMAP_NEAREST 9985,NEAREST_MIPMAP_LINEAR 9986,LINEAR_MIPMAP_LINEAR 9987,TEXTURE_MAG_FILTER 10240,
TEXTURE_MIN_FILTER 10241,TEXTURE_WRAP_S 10242,TEXTURE_WRAP_T 10243,TEXTURE 5890,TEXTURE_CUBE_MAP 34067,TEXTURE_BINDING_CUBE_MAP 34068,
TEXTURE_CUBE_MAP_POSITIVE_X 34069,TEXTURE_CUBE_MAP_NEGATIVE_X 34070,TEXTURE_CUBE_MAP_POSITIVE_Y 34071,TEXTURE_CUBE_MAP_NEGATIVE_Y 34072,
TEXTURE_CUBE_MAP_POSITIVE_Z 34073,TEXTURE_CUBE_MAP_NEGATIVE_Z 34074,MAX_CUBE_MAP_TEXTURE_SIZE 34076,TEXTURE0 33984,TEXTURE1 33985,TEXTURE2 33986,
TEXTURE3 33987,TEXTURE4 33988,TEXTURE5 33989,TEXTURE6 33990,TEXTURE7 33991,TEXTURE8 33992,TEXTURE9 33993,TEXTURE10 33994,TEXTURE11 33995,
TEXTURE12 33996,TEXTURE13 33997,TEXTURE14 33998,TEXTURE15 33999,TEXTURE16 34000,TEXTURE17 34001,TEXTURE18 34002,TEXTURE19 34003,TEXTURE20 34004,
TEXTURE21 34005,TEXTURE22 34006,TEXTURE23 34007,TEXTURE24 34008,TEXTURE25 34009,TEXTURE26 34010,TEXTURE27 34011,TEXTURE28 34012,TEXTURE29 34013,
TEXTURE30 34014,TEXTURE31 34015,ACTIVE_TEXTURE 34016,REPEAT 10497,CLAMP_TO_EDGE 33071,MIRRORED_REPEAT 33648,FLOAT_VEC2 35664,FLOAT_VEC3 35665,
FLOAT_VEC4 35666,INT_VEC2 35667,INT_VEC3 35668,INT_VEC4 35669,BOOL 35670,BOOL_VEC2 35671,BOOL_VEC3 35672,BOOL_VEC4 35673,FLOAT_MAT2 35674,
FLOAT_MAT3 35675,FLOAT_MAT4 35676,SAMPLER_2D 35678,SAMPLER_CUBE 35680,VERTEX_ATTRIB_ARRAY_ENABLED 34338,VERTEX_ATTRIB_ARRAY_SIZE 34339,
VERTEX_ATTRIB_ARRAY_STRIDE 34340,VERTEX_ATTRIB_ARRAY_TYPE 34341,VERTEX_ATTRIB_ARRAY_NORMALIZED 34922,VERTEX_ATTRIB_ARRAY_POINTER 34373,
VERTEX_ATTRIB_ARRAY_BUFFER_BINDING 34975,IMPLEMENTATION_COLOR_READ_TYPE 35738,IMPLEMENTATION_COLOR_READ_FORMAT 35739,COMPILE_STATUS 35713,
LOW_FLOAT 36336,MEDIUM_FLOAT 36337,HIGH_FLOAT 36338,LOW_INT 36339,MEDIUM_INT 36340,HIGH_INT 36341,FRAMEBUFFER 36160,RENDERBUFFER 36161,RGBA4 32854,
RGB5_A1 32855,RGB565 36194,DEPTH_COMPONENT16 33189,STENCIL_INDEX8 36168,DEPTH_STENCIL 34041,RENDERBUFFER_WIDTH 36162,RENDERBUFFER_HEIGHT 36163,
RENDERBUFFER_INTERNAL_FORMAT 36164,RENDERBUFFER_RED_SIZE 36176,RENDERBUFFER_GREEN_SIZE 36177,RENDERBUFFER_BLUE_SIZE 36178,
RENDERBUFFER_ALPHA_SIZE 36179,RENDERBUFFER_DEPTH_SIZE 36180,RENDERBUFFER_STENCIL_SIZE 36181,FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE 36048,
FRAMEBUFFER_ATTACHMENT_OBJECT_NAME 36049,FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL 36050,FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE 36051,
COLOR_ATTACHMENT0 36064,DEPTH_ATTACHMENT 36096,STENCIL_ATTACHMENT 36128,DEPTH_STENCIL_ATTACHMENT 33306,NONE 0,FRAMEBUFFER_COMPLETE 36053,
FRAMEBUFFER_INCOMPLETE_ATTACHMENT 36054,FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT 36055,FRAMEBUFFER_INCOMPLETE_DIMENSIONS 36057,
FRAMEBUFFER_UNSUPPORTED 36061,FRAMEBUFFER_BINDING 36006,RENDERBUFFER_BINDING 36007,MAX_RENDERBUFFER_SIZE 34024,INVALID_FRAMEBUFFER_OPERATION 1286,
UNPACK_FLIP_Y_WEBGL 37440,UNPACK_PREMULTIPLY_ALPHA_WEBGL 37441,CONTEXT_LOST_WEBGL 37442,UNPACK_COLORSPACE_CONVERSION_WEBGL 37443,
BROWSER_DEFAULT_WEBGL 37444,RGB8 32849,RGBA8 32856,`
	constants2 = `READ_BUFFER 3074,UNPACK_ROW_LENGTH 3314,UNPACK_SKIP_ROWS 3315,UNPACK_SKIP_PIXELS 3316,PACK_ROW_LENGTH 3330,PACK_SKIP_ROWS 3331,PACK_SKIP_PIXELS 3332,
COLOR 6144,DEPTH 6145,STENCIL 6146,RED 6403,RGB10_A2 32857,TEXTURE_BINDING_3D 32874,UNPACK_SKIP_IMAGES 32877,UNPACK_IMAGE_HEIGHT 32878,
TEXTURE_3D 32879,TEXTURE_WRAP_R 32882,MAX_3D_TEXTURE_SIZE 32883,UNSIGNED_INT_2_10_10_10_REV 33640,MAX_ELEMENTS_VERTICES 33000,
MAX_ELEMENTS_INDICES 33001,TEXTURE_MIN_LOD 33082,TEXTURE_MAX_LOD 33083,TEXTURE_BASE_LEVEL 33084,TEXTURE_MAX_LEVEL 33085,MIN 32775,MAX 32776,
DEPTH_COMPONENT24 33190,MAX_TEXTURE_LOD_BIAS 34045,TEXTURE_COMPARE_MODE 34892,TEXTURE_COMPARE_FUNC 34893,CURRENT_QUERY 34917,QUERY_RESULT 34918,
QUERY_RESULT_AVAILABLE 34919,STREAM_READ 35041,STREAM_COPY 35042,STATIC_READ 35045,STATIC_COPY 35046,DYNAMIC_READ 35049,DYNAMIC_COPY 35050,
MAX_DRAW_BUFFERS 34852,DRAW_BUFFER0 34853,DRAW_BUFFER1 34854,DRAW_BUFFER2 34855,DRAW_BUFFER3 34856,DRAW_BUFFER4 34857,DRAW_BUFFER5 34858,
DRAW_BUFFER6 34859,DRAW_BUFFER7 34860,DRAW_BUFFER8 34861,DRAW_BUFFER9 34862,DRAW_BUFFER10 34863,DRAW_BUFFER11 34864,DRAW_BUFFER12 34865,
DRAW_BUFFER13 34866,DRAW_BUFFER14 34867,DRAW_BUFFER15 34868,MAX_FRAGMENT_UNIFORM_COMPONENTS 35657,MAX_VERTEX_UNIFORM_COMPONENTS 35658,SAMPLER_3D 35679,
SAMPLER_2D_SHADOW 35682,FRAGMENT_SHADER_DERIVATIVE_HINT 35723,PIXEL_PACK_BUFFER 35051,PIXEL_UNPACK_BUFFER 35052,PIXEL_PACK_BUFFER_BINDING 35053,
PIXEL_UNPACK_BUFFER_BINDING 35055,FLOAT_MAT2x3 35685,FLOAT_MAT2x4 35686,FLOAT_MAT3x2 35687,FLOAT_MAT3x4 35688,FLOAT_MAT4x2 35689,FLOAT_MAT4x3 35690,
SRGB 35904,SRGB8 35905,SRGB8_ALPHA8 35907,COMPARE_REF_TO_TEXTURE 34894,RGBA32F 34836,RGB32F 34837,RGBA16F 34842,RGB16F 34843,
VERTEX_ATTRIB_ARRAY_INTEGER 35069,MAX_ARRAY_TEXTURE_LAYERS 35071,MIN_PROGRAM_TEXEL_OFFSET 35076,MAX_PROGRAM_TEXEL_OFFSET 35077,
MAX_VARYING_COMPONENTS 35659,TEXTURE_2D_ARRAY 35866,TEXTURE_BINDING_2D_ARRAY 35869,R11F_G11F_B10F 35898,UNSIGNED_INT_10F_11F_11F_REV 35899,
RGB9_E5 35901,UNSIGNED_INT_5_9_9_9_REV 35902,TRANSFORM_FEEDBACK_BUFFER_MODE 35967,MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS 35968,
TRANSFORM_FEEDBACK_VARYINGS 35971,TRANSFORM_FEEDBACK_BUFFER_START 35972,TRANSFORM_FEEDBACK_BUFFER_SIZE 35973,
TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN 35976,RASTERIZER_DISCARD 35977,MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS 35978,
MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS 35979,INTERLEAVED_ATTRIBS 35980,SEPARATE_ATTRIBS 35981,TRANSFORM_FEEDBACK_BUFFER 35982,
TRANSFORM_FEEDBACK_BUFFER_BINDING 35983,RGBA32UI 36208,RGB32UI 36209,RGBA16UI 36214,RGB16UI 36215,RGBA8UI 36220,RGB8UI 36221,RGBA32I 36226,
RGB32I 36227,RGBA16I 36232,RGB16I 36233,RGBA8I 36238,RGB8I 36239,RED_INTEGER 36244,RGB_INTEGER 36248,RGBA_INTEGER 36249,SAMPLER_2D_ARRAY 36289,
SAMPLER_2D_ARRAY_SHADOW 36292,SAMPLER_CUBE_SHADOW 36293,UNSIGNED_INT_VEC2 36294,UNSIGNED_INT_VEC3 36295,UNSIGNED_INT_VEC4 36296,INT_SAMPLER_2D 36298,
INT_SAMPLER_3D 36299,INT_SAMPLER_CUBE 36300,INT_SAMPLER_2D_ARRAY 36303,UNSIGNED_INT_SAMPLER_2D 36306,UNSIGNED_INT_SAMPLER_3D 36307,
UNSIGNED_INT_SAMPLER_CUBE 36308,UNSIGNED_INT_SAMPLER_2D_ARRAY 36311,DEPTH_COMPONENT32F 36012,DEPTH32F_STENCIL8 36013,
FLOAT_32_UNSIGNED_INT_24_8_REV 36269,FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING 33296,FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE 33297,
FRAMEBUFFER_ATTACHMENT_RED_SIZE 33298,FRAMEBUFFER_ATTACHMENT_GREEN_SIZE 33299,FRAMEBUFFER_ATTACHMENT_BLUE_SIZE 33300,
FRAMEBUFFER_ATTACHMENT_ALPHA_SIZE 33301,FRAMEBUFFER_ATTACHMENT_DEPTH_SIZE 33302,FRAMEBUFFER_ATTACHMENT_STENCIL_SIZE 33303,FRAMEBUFFER_DEFAULT 33304,
UNSIGNED_INT_24_8 34042,DEPTH24_STENCIL8 35056,UNSIGNED_NORMALIZED 35863,DRAW_FRAMEBUFFER_BINDING 36006,READ_FRAMEBUFFER 36008,DRAW_FRAMEBUFFER 36009,
READ_FRAMEBUFFER_BINDING 36010,RENDERBUFFER_SAMPLES 36011,FRAMEBUFFER_ATTACHMENT_TEXTURE_LAYER 36052,MAX_COLOR_ATTACHMENTS 36063,
COLOR_ATTACHMENT1 36065,COLOR_ATTACHMENT2 36066,COLOR_ATTACHMENT3 36067,COLOR_ATTACHMENT4 36068,COLOR_ATTACHMENT5 36069,COLOR_ATTACHMENT6 36070,
COLOR_ATTACHMENT7 36071,COLOR_ATTACHMENT8 36072,COLOR_ATTACHMENT9 36073,COLOR_ATTACHMENT10 36074,COLOR_ATTACHMENT11 36075,COLOR_ATTACHMENT12 36076,
COLOR_ATTACHMENT13 36077,COLOR_ATTACHMENT14 36078,COLOR_ATTACHMENT15 36079,FRAMEBUFFER_INCOMPLETE_MULTISAMPLE 36182,MAX_SAMPLES 36183,HALF_FLOAT 5131,
RG 33319,RG_INTEGER 33320,R8 33321,RG8 33323,R16F 33325,R32F 33326,RG16F 33327,RG32F 33328,R8I 33329,R8UI 33330,R16I 33331,R16UI 33332,R32I 33333,
R32UI 33334,RG8I 33335,RG8UI 33336,RG16I 33337,RG16UI 33338,RG32I 33339,RG32UI 33340,VERTEX_ARRAY_BINDING 34229,R8_SNORM 36756,RG8_SNORM 36757,
RGB8_SNORM 36758,RGBA8_SNORM 36759,SIGNED_NORMALIZED 36764,COPY_READ_BUFFER 36662,COPY_WRITE_BUFFER 36663,COPY_READ_BUFFER_BINDING 36662,
COPY_WRITE_BUFFER_BINDING 36663,UNIFORM_BUFFER 35345,UNIFORM_BUFFER_BINDING 35368,UNIFORM_BUFFER_START 35369,UNIFORM_BUFFER_SIZE 35370,
MAX_VERTEX_UNIFORM_BLOCKS 35371,MAX_FRAGMENT_UNIFORM_BLOCKS 35373,MAX_COMBINED_UNIFORM_BLOCKS 35374,MAX_UNIFORM_BUFFER_BINDINGS 35375,
MAX_UNIFORM_BLOCK_SIZE 35376,MAX_COMBINED_VERTEX_UNIFORM_COMPONENTS 35377,MAX_COMBINED_FRAGMENT_UNIFORM_COMPONENTS 35379,
UNIFORM_BUFFER_OFFSET_ALIGNMENT 35380,ACTIVE_UNIFORM_BLOCKS 35382,UNIFORM_TYPE 35383,UNIFORM_SIZE 35384,UNIFORM_BLOCK_INDEX 35386,UNIFORM_OFFSET 35387,
UNIFORM_ARRAY_STRIDE 35388,UNIFORM_MATRIX_STRIDE 35389,UNIFORM_IS_ROW_MAJOR 35390,UNIFORM_BLOCK_BINDING 35391,UNIFORM_BLOCK_DATA_SIZE 35392,
UNIFORM_BLOCK_ACTIVE_UNIFORMS 35394,UNIFORM_BLOCK_ACTIVE_UNIFORM_INDICES 35395,UNIFORM_BLOCK_REFERENCED_BY_VERTEX_SHADER 35396,
UNIFORM_BLOCK_REFERENCED_BY_FRAGMENT_SHADER 35398,INVALID_INDEX 4294967295,MAX_VERTEX_OUTPUT_COMPONENTS 37154,MAX_FRAGMENT_INPUT_COMPONENTS 37157,
MAX_SERVER_WAIT_TIMEOUT 37137,OBJECT_TYPE 37138,SYNC_CONDITION 37139,SYNC_STATUS 37140,SYNC_FLAGS 37141,SYNC_FENCE 37142,
SYNC_GPU_COMMANDS_COMPLETE 37143,UNSIGNALED 37144,SIGNALED 37145,ALREADY_SIGNALED 37146,TIMEOUT_EXPIRED 37147,CONDITION_SATISFIED 37148,
WAIT_FAILED 37149,SYNC_FLUSH_COMMANDS_BIT 1,VERTEX_ATTRIB_ARRAY_DIVISOR 35070,ANY_SAMPLES_PASSED 35887,ANY_SAMPLES_PASSED_CONSERVATIVE 36202,
SAMPLER_BINDING 35097,RGB10_A2UI 36975,INT_2_10_10_10_REV 36255,TRANSFORM_FEEDBACK 36386,TRANSFORM_FEEDBACK_PAUSED 36387,
TRANSFORM_FEEDBACK_ACTIVE 36388,TRANSFORM_FEEDBACK_BINDING 36389,TEXTURE_IMMUTABLE_FORMAT 37167,MAX_ELEMENT_INDEX 36203,TEXTURE_IMMUTABLE_LEVELS 33503,
TIMEOUT_IGNORED -1,MAX_CLIENT_WAIT_TIMEOUT_WEBGL 37447,`
)

// Constants returns the constants that the contexts of the given version
// have, by name.
func Constants(version int) map[string]int64 {
	text := constants1
	if version == 2 {
		text += constants2
	}
	m := map[string]int64{}
	for c := range strings.SplitSeq(text, ",") {
		if name, v, ok := strings.Cut(strings.TrimSpace(c), " "); ok {
			m[name], _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return m
}
